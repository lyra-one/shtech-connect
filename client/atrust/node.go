package atrust

import (
	"context"
	"io"
	"strconv"
	"strings"
	"time"

	"github.com/mythologyli/zju-connect/client"
	"github.com/mythologyli/zju-connect/internal/ping"
	"github.com/mythologyli/zju-connect/log"
)

const pingNum = 3

type NodeGroup struct {
	WAN []string
	LAN []string
}

type NodeProbeResult struct {
	Group     string `json:"group"`
	Node      string `json:"node"`
	Tier      string `json:"tier"`
	Success   int    `json:"success"`
	Total     int    `json:"total"`
	AvgMS     int64  `json:"avg_ms"`
	ScoreMS   int64  `json:"score_ms"`
	Reachable bool   `json:"reachable"`
}

type NodeStatusSnapshot struct {
	MajorGroup  string            `json:"major_group"`
	BestNodes   map[string]string `json:"best_nodes"`
	Retained    map[string]bool   `json:"retained_stale,omitempty"`
	LastProbeAt time.Time         `json:"last_probe_at,omitempty"`
	Details     []NodeProbeResult `json:"details,omitempty"`
}

func (c *Client) recordNodeProbe(details []NodeProbeResult, retained map[string]bool) {
	c.nodeStatusMu.Lock()
	c.lastNodeProbeAt = time.Now()
	c.lastNodeProbeDetail = append([]NodeProbeResult(nil), details...)
	if len(retained) > 0 {
		copied := make(map[string]bool, len(retained))
		for k, v := range retained {
			copied[k] = v
		}
		c.lastNodeRetained = copied
	} else {
		c.lastNodeRetained = nil
	}
	c.nodeStatusMu.Unlock()
}

func (c *Client) NodeStatus() NodeStatusSnapshot {
	c.BestNodesRWMutex.RLock()
	best := make(map[string]string, len(c.BestNodes))
	for k, v := range c.BestNodes {
		best[k] = v
	}
	c.BestNodesRWMutex.RUnlock()

	c.nodeStatusMu.RLock()
	var retained map[string]bool
	if len(c.lastNodeRetained) > 0 {
		retained = make(map[string]bool, len(c.lastNodeRetained))
		for k, v := range c.lastNodeRetained {
			retained[k] = v
		}
	}
	details := append([]NodeProbeResult(nil), c.lastNodeProbeDetail...)
	probeAt := c.lastNodeProbeAt
	c.nodeStatusMu.RUnlock()

	return NodeStatusSnapshot{
		MajorGroup:  c.MajorNodeGroup,
		BestNodes:   best,
		Retained:    retained,
		LastProbeAt: probeAt,
		Details:     details,
	}
}

type nodeGroupsProbeFunc func(map[string][]string) map[string]string

func getBestNodes(nodeGroups map[string]NodeGroup, dialContext client.DialContextFunc, keyLogWriter io.Writer) map[string]string {
	best, _ := getBestNodesWithDetails(nodeGroups, dialContext, keyLogWriter)
	return best
}

func getBestNodesWithDetails(nodeGroups map[string]NodeGroup, dialContext client.DialContextFunc, keyLogWriter io.Writer) (map[string]string, []NodeProbeResult) {
	var details []NodeProbeResult
	best := selectBestNodes(nodeGroups, func(groups map[string][]string) map[string]string {
		tier := "wan"
		for g, nodes := range groups {
			if len(nodeGroups[g].LAN) > 0 && len(nodes) == len(nodeGroups[g].LAN) && strings.Join(nodes, ",") == strings.Join(nodeGroups[g].LAN, ",") {
				tier = "lan"
			}
			break
		}
		found, batch := getBestReachableNodesWithDetails(groups, tier, dialContext, keyLogWriter)
		details = append(details, batch...)
		return found
	})
	return best, details
}

func selectBestNodes(nodeGroups map[string]NodeGroup, probe nodeGroupsProbeFunc) map[string]string {
	wanNodeGroups := make(map[string][]string, len(nodeGroups))
	for group, nodes := range nodeGroups {
		wanNodeGroups[group] = nodes.WAN
	}
	bestNodes := probe(wanNodeGroups)

	fallbackNodeGroups := make(map[string][]string)
	for group, nodes := range nodeGroups {
		if bestNodes[group] == "" && len(nodes.LAN) > 0 {
			fallbackNodeGroups[group] = nodes.LAN
		}
	}

	if len(fallbackNodeGroups) == 0 {
		return bestNodes
	}
	for group, node := range probe(fallbackNodeGroups) {
		bestNodes[group] = node
	}
	return bestNodes
}

func getBestReachableNodesWithDetails(nodeGroups map[string][]string, tier string, dialContext client.DialContextFunc, keyLogWriter io.Writer) (map[string]string, []NodeProbeResult) {
	bestNodes := make(map[string]string)
	var details []NodeProbeResult
	for group, nodes := range nodeGroups {
		if len(nodes) > 0 {
			var pingList []*ping.TCPing
			var validNodes []string
			var chList []<-chan struct{}

			for _, node := range nodes {
				parts := strings.Split(node, ":")
				if len(parts) != 2 {
					continue
				}
				host := parts[0]
				port, err := strconv.Atoi(parts[1])
				if err != nil {
					continue
				}

				tcping := ping.NewTCPing()
				tcping.SetDialContext(dialContext)
				tcping.SetKeyLogWriter(keyLogWriter)
				target := ping.Target{
					Protocol: ping.TCP,
					Host:     host,
					Port:     port,
					Counter:  pingNum,
					Interval: time.Duration(0.5 * float64(time.Second)),
					Timeout:  time.Duration(1 * float64(time.Second)),
				}
				tcping.SetTarget(&target)

				validNodes = append(validNodes, node)
				pingList = append(pingList, tcping)
				ch := tcping.Start()
				chList = append(chList, ch)
			}

			for _, ch := range chList {
				<-ch
			}

			bestScore := time.Duration(0)
			bestNode := ""
			for i, tcping := range pingList {
				result := tcping.Result()
				score, reachable := nodeProbeScore(result)
				entry := NodeProbeResult{
					Group:     group,
					Node:      validNodes[i],
					Tier:      tier,
					Reachable: reachable,
				}
				if result != nil {
					entry.Success = result.SuccessCounter
					entry.Total = result.Counter
					if result.SuccessCounter > 0 {
						entry.AvgMS = result.Avg().Milliseconds()
					}
				}
				if reachable {
					entry.ScoreMS = score.Milliseconds()
					if bestScore == 0 || score < bestScore {
						bestNode = validNodes[i]
						bestScore = score
					}
				} else {
					log.Printf("Node probe unreachable: group=%s tier=%s node=%s success=%d/%d", group, tier, entry.Node, entry.Success, entry.Total)
				}
				details = append(details, entry)
			}

			if bestNode != "" {
				bestNodes[group] = bestNode
				log.Printf("Best node in group %s: %s with quality score %d ms", group, bestNode, bestScore.Milliseconds())
			}
		}
	}

	return bestNodes, details
}

func nodeProbeScore(result *ping.Result) (time.Duration, bool) {
	if result == nil || result.SuccessCounter == 0 {
		return 0, false
	}
	penalty := time.Second
	if result.Target != nil && result.Target.Timeout > 0 {
		penalty = result.Target.Timeout
	}
	return result.Avg() + time.Duration(result.Failed())*penalty, true
}

func mergeBestNodesPreservingPrevious(previous, probed map[string]string) (map[string]string, map[string]bool) {
	merged := make(map[string]string, len(probed)+len(previous))
	for group, node := range probed {
		if node != "" {
			merged[group] = node
		}
	}
	var retained map[string]bool
	for group, prevNode := range previous {
		if prevNode == "" {
			continue
		}
		if merged[group] == "" {
			merged[group] = prevNode
			if retained == nil {
				retained = make(map[string]bool)
			}
			retained[group] = true
		}
	}
	return merged, retained
}

func (c *Client) updateBestNodes(ctx context.Context, interval time.Duration) {
	ticker := time.NewTicker(interval)
	defer ticker.Stop()

	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}

		probed, details := getBestNodesWithDetails(c.NodeGroups, c.underlayDialer.DialContext, c.tlsKeyLogWriter)
		c.BestNodesRWMutex.Lock()
		merged, retained := mergeBestNodesPreservingPrevious(c.BestNodes, probed)
		c.BestNodes = merged
		c.BestNodesRWMutex.Unlock()
		for group := range retained {
			log.Printf("WARN: Node probe found no reachable node for group %s; keeping previous node %s", group, merged[group])
		}
		c.recordNodeProbe(details, retained)

		c.l3TunnelMu.Lock()
		tunnel := c.l3Tunnel
		c.l3TunnelMu.Unlock()
		if tunnel != nil {
			tunnel.evictStaleConns(merged, c.MajorNodeGroup)
		}
	}
}
