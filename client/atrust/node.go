// Modified by shtech-connect on 2026-12-21 (AGPL-3.0); see PATCHES.md.
package atrust

import (
	"context"
	"crypto/tls"
	"errors"
	"fmt"
	"io"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/mythologyli/zju-connect/client"
	"github.com/mythologyli/zju-connect/internal/ping"
	"github.com/mythologyli/zju-connect/log"
)

const (
	pingNum                = 3
	defaultRaceStagger     = 200 * time.Millisecond
	defaultNodeCooldown    = 45 * time.Second
	defaultNodeDialTimeout = 5 * time.Second
)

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

// GatewayAddrs returns a sorted, deduplicated list of all configured WAN and
// LAN gateway host:port addresses across all node groups.
func (c *Client) GatewayAddrs() []string {
	seen := make(map[string]struct{})
	for _, ng := range c.NodeGroups {
		for _, addr := range ng.WAN {
			if a := strings.TrimSpace(addr); a != "" {
				seen[a] = struct{}{}
			}
		}
		for _, addr := range ng.LAN {
			if a := strings.TrimSpace(addr); a != "" {
				seen[a] = struct{}{}
			}
		}
	}
	addrs := make([]string, 0, len(seen))
	for a := range seen {
		addrs = append(addrs, a)
	}
	sort.Strings(addrs)
	return addrs
}

func (c *Client) candidateNodes(nodeGroupID string) []string {
	seen := make(map[string]struct{})
	ordered := make([]string, 0, 4)
	add := func(addr string) {
		addr = strings.TrimSpace(addr)
		if addr == "" {
			return
		}
		if _, ok := seen[addr]; ok {
			return
		}
		seen[addr] = struct{}{}
		ordered = append(ordered, addr)
	}

	c.BestNodesRWMutex.RLock()
	add(c.BestNodes[nodeGroupID])
	if c.MajorNodeGroup != "" && c.MajorNodeGroup != nodeGroupID {
		add(c.BestNodes[c.MajorNodeGroup])
	}
	c.BestNodesRWMutex.RUnlock()

	ng := c.NodeGroups[nodeGroupID]
	for _, addr := range ng.WAN {
		add(addr)
	}
	for _, addr := range ng.LAN {
		add(addr)
	}
	if len(ordered) == 0 && c.MajorNodeGroup != "" && c.MajorNodeGroup != nodeGroupID {
		major := c.NodeGroups[c.MajorNodeGroup]
		for _, addr := range major.WAN {
			add(addr)
		}
		for _, addr := range major.LAN {
			add(addr)
		}
	}
	if len(ordered) <= 1 {
		return ordered
	}

	now := time.Now()
	ready := make([]string, 0, len(ordered))
	cooling := make([]string, 0)
	c.nodeCooldownMu.Lock()
	for _, addr := range ordered {
		if until, ok := c.nodeCooldown[addr]; ok && until.After(now) {
			cooling = append(cooling, addr)
			continue
		}
		if _, ok := c.nodeCooldown[addr]; ok {
			delete(c.nodeCooldown, addr)
		}
		ready = append(ready, addr)
	}
	c.nodeCooldownMu.Unlock()
	return append(ready, cooling...)
}

func (c *Client) markNodeFailed(addr string) {
	c.nodeCooldownMu.Lock()
	if c.nodeCooldown == nil {
		c.nodeCooldown = make(map[string]time.Time)
	}
	prev, had := c.nodeCooldown[addr]
	until := time.Now().Add(defaultNodeCooldown)
	c.nodeCooldown[addr] = until
	c.nodeCooldownMu.Unlock()
	if !had || !prev.After(time.Now()) {
		log.Printf("WARN: Node TLS dial failed; cooling down node=%s for %s", addr, defaultNodeCooldown)
	}
}

func (c *Client) markNodeSucceeded(nodeGroupID, addr string) {
	c.nodeCooldownMu.Lock()
	delete(c.nodeCooldown, addr)
	c.nodeCooldownMu.Unlock()

	targetGroup := nodeGroupID
	if targetGroup == "" {
		targetGroup = c.MajorNodeGroup
	}
	if targetGroup == "" {
		return
	}
	c.BestNodesRWMutex.Lock()
	if c.BestNodes == nil {
		c.BestNodes = make(map[string]string)
	}
	prev := c.BestNodes[targetGroup]
	if prev != addr {
		c.BestNodes[targetGroup] = addr
		c.BestNodesRWMutex.Unlock()
		log.Printf("Node switched via staggered race: group=%s prev=%s winner=%s", targetGroup, prev, addr)
		return
	}
	c.BestNodesRWMutex.Unlock()
}

type tlsNodeDialFunc func(ctx context.Context, addr string, cfg *tls.Config) (*tls.Conn, error)

func drainRaceResults(resCh <-chan raceDialResult, remaining int) {
	if remaining <= 0 {
		return
	}
	go func() {
		for i := 0; i < remaining; i++ {
			r := <-resCh
			if r.conn != nil {
				_ = r.conn.Close()
			}
		}
	}()
}

type raceDialResult struct {
	addr string
	conn *tls.Conn
	err  error
}

// raceDialTLS launches candidates with staggered delays and returns the first
// connection that completes a full TLS handshake (never trusting bare TCP SYN,
// which a transparent proxy loop would falsely accept).
func raceDialTLS(ctx context.Context, candidates []string, cfg *tls.Config, stagger time.Duration, dialFn tlsNodeDialFunc, onFail func(string)) (*tls.Conn, string, error) {
	if len(candidates) == 0 {
		return nil, "", errors.New("no candidate nodes")
	}
	if len(candidates) == 1 {
		conn, err := dialFn(ctx, candidates[0], cfg)
		if err != nil {
			if ctx.Err() == nil && onFail != nil {
				onFail(candidates[0])
			}
			return nil, "", err
		}
		return conn, candidates[0], nil
	}
	if stagger <= 0 {
		stagger = defaultRaceStagger
	}

	raceCtx, cancel := context.WithCancel(ctx)
	defer cancel()

	resCh := make(chan raceDialResult, len(candidates))
	launched := 0
	completed := 0
	launch := func() {
		addr := candidates[launched]
		launched++
		go func(target string) {
			conn, err := dialFn(raceCtx, target, cfg)
			resCh <- raceDialResult{addr: target, conn: conn, err: err}
		}(addr)
	}

	launch()
	timer := time.NewTimer(stagger)
	defer func() {
		if !timer.Stop() {
			select {
			case <-timer.C:
			default:
			}
		}
	}()
	timerC := timer.C

	var errs []error
	for completed < len(candidates) {
		select {
		case res := <-resCh:
			completed++
			if res.err == nil && res.conn != nil {
				cancel()
				drainRaceResults(resCh, launched-completed)
				return res.conn, res.addr, nil
			}
			if raceCtx.Err() == nil && onFail != nil {
				onFail(res.addr)
			}
			if res.err != nil {
				errs = append(errs, fmt.Errorf("%s: %w", res.addr, res.err))
			}
			if launched < len(candidates) && raceCtx.Err() == nil {
				if !timer.Stop() {
					select {
					case <-timer.C:
					default:
					}
				}
				launch()
				if launched < len(candidates) {
					timer.Reset(stagger)
					timerC = timer.C
				} else {
					timerC = nil
				}
			}
		case <-timerC:
			if launched < len(candidates) && raceCtx.Err() == nil {
				launch()
				if launched < len(candidates) {
					timer.Reset(stagger)
					timerC = timer.C
				} else {
					timerC = nil
				}
			} else {
				timerC = nil
			}
		case <-ctx.Done():
			cancel()
			drainRaceResults(resCh, launched-completed)
			return nil, "", ctx.Err()
		}
	}
	return nil, "", fmt.Errorf("all aTrust gateways failed: %w", errors.Join(errs...))
}

func (c *Client) dialNodeTLS(ctx context.Context, nodeGroupID string, cfg *tls.Config) (*tls.Conn, string, error) {
	candidates := c.candidateNodes(nodeGroupID)
	if len(candidates) == 0 {
		return nil, "", fmt.Errorf("no available aTrust node for group %q", nodeGroupID)
	}
	conn, winner, err := raceDialTLS(ctx, candidates, cfg, defaultRaceStagger, func(attemptCtx context.Context, addr string, tlsCfg *tls.Config) (*tls.Conn, error) {
		dialCtx, cancel := context.WithTimeout(attemptCtx, defaultNodeDialTimeout)
		defer cancel()
		return dialTLSContext(dialCtx, c.underlayDialer, "tcp", addr, tlsCfg)
	}, c.markNodeFailed)
	if err != nil {
		return nil, "", err
	}
	c.markNodeSucceeded(nodeGroupID, winner)
	return conn, winner, nil
}
