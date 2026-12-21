package atrust

import (
	"context"
	"crypto/tls"
	"errors"
	"net"
	"reflect"
	"sync/atomic"
	"testing"
	"time"

	"github.com/mythologyli/zju-connect/internal/ping"
)

func TestParseResourceSeparatesWANAndLANNodes(t *testing.T) {
	client := NewClient(ClientOptions{})
	client.serverAddress = "vpn.example.com"
	resource := []byte(`{
		"data": {
			"appList": {
				"data": {
					"config": {
						"nodeGroupConf": {
							"majorNodeGroup": {"id": "group"},
							"nodeGroupList": [{
								"id": "group",
								"addressInfo": [
									{"address": "wan.example.com:441", "type": "wan"},
									{"address": "lan.example.com:441", "type": "lan"}
								]
							}]
						}
					}
				}
			}
		}
	}`)

	if err := client.parseResource(resource); err != nil {
		t.Fatalf("parseResource() error = %v", err)
	}
	if got, want := client.NodeGroups["group"].WAN, []string{"wan.example.com:441"}; !reflect.DeepEqual(got, want) {
		t.Fatalf("WAN nodes = %v, want %v", got, want)
	}
	if got, want := client.NodeGroups["group"].LAN, []string{"lan.example.com:441"}; !reflect.DeepEqual(got, want) {
		t.Fatalf("LAN nodes = %v, want %v", got, want)
	}
}

func TestNodeProbeScoreAcceptsPartialReachabilityWithLossPenalty(t *testing.T) {
	target := &ping.Target{Counter: 3, Timeout: time.Second}
	partial := &ping.Result{Counter: 3, SuccessCounter: 2, TotalDuration: 40 * time.Millisecond, Target: target}
	stable := &ping.Result{Counter: 3, SuccessCounter: 3, TotalDuration: 150 * time.Millisecond, Target: target}
	partialScore, reachable := nodeProbeScore(partial)
	if !reachable {
		t.Fatal("partially reachable node was rejected")
	}
	stableScore, reachable := nodeProbeScore(stable)
	if !reachable {
		t.Fatal("stable node was rejected")
	}
	if partialScore <= stableScore {
		t.Fatalf("partial score %s should be worse than stable score %s", partialScore, stableScore)
	}
	if _, reachable := nodeProbeScore(&ping.Result{Counter: 3, Target: target}); reachable {
		t.Fatal("unreachable node was accepted")
	}
}

func TestSelectBestNodesPrefersReachableWAN(t *testing.T) {
	nodeGroups := map[string]NodeGroup{
		"group": {
			WAN: []string{"wan-a:441", "wan-b:441"},
			LAN: []string{"lan-a:441"},
		},
	}
	wanNodeGroups := map[string][]string{"group": {"wan-a:441", "wan-b:441"}}
	var probed []map[string][]string

	got := selectBestNodes(nodeGroups, func(nodeGroups map[string][]string) map[string]string {
		probed = append(probed, nodeGroups)
		return map[string]string{"group": "wan-b:441"}
	})

	if got["group"] != "wan-b:441" {
		t.Fatalf("selected node = %q, want reachable WAN node", got["group"])
	}
	if len(probed) != 1 || !reflect.DeepEqual(probed[0], wanNodeGroups) {
		t.Fatalf("probed node groups = %v, want only WAN nodes", probed)
	}
}

func TestSelectBestNodesFallsBackToLANWhenWANUnreachable(t *testing.T) {
	nodeGroups := map[string]NodeGroup{
		"group": {
			WAN: []string{"wan-a:441"},
			LAN: []string{"lan-a:441", "lan-b:441"},
		},
	}
	wanNodeGroups := map[string][]string{"group": {"wan-a:441"}}
	lanNodeGroups := map[string][]string{"group": {"lan-a:441", "lan-b:441"}}
	var probed []map[string][]string

	got := selectBestNodes(nodeGroups, func(nodeGroups map[string][]string) map[string]string {
		probed = append(probed, nodeGroups)
		if reflect.DeepEqual(nodeGroups, lanNodeGroups) {
			return map[string]string{"group": "lan-b:441"}
		}
		return map[string]string{}
	})

	if got["group"] != "lan-b:441" {
		t.Fatalf("selected node = %q, want reachable LAN node", got["group"])
	}
	wantProbed := []map[string][]string{wanNodeGroups, lanNodeGroups}
	if !reflect.DeepEqual(probed, wantProbed) {
		t.Fatalf("probed node groups = %v, want %v", probed, wantProbed)
	}
}

func TestSelectBestNodesOmitsGroupWhenNoNodeReachable(t *testing.T) {
	got := selectBestNodes(
		map[string]NodeGroup{
			"group": {
				WAN: []string{"wan-a:441"},
				LAN: []string{"lan-a:441"},
			},
		},
		func(map[string][]string) map[string]string {
			return map[string]string{}
		},
	)

	if _, ok := got["group"]; ok {
		t.Fatalf("selected unreachable node %q", got["group"])
	}
}

func TestMergeBestNodesPreservingPrevious(t *testing.T) {
	prev := map[string]string{"g1": "119.78.254.241:441", "g2": "59.78.171.241:441"}
	probed := map[string]string{"g2": "119.78.254.241:441"}
	merged, retained := mergeBestNodesPreservingPrevious(prev, probed)
	if merged["g1"] != "119.78.254.241:441" {
		t.Fatalf("expected g1 to keep previous node, got %q", merged["g1"])
	}
	if !retained["g1"] {
		t.Fatal("expected g1 to be marked retained")
	}
	if merged["g2"] != "119.78.254.241:441" || retained["g2"] {
		t.Fatalf("expected g2 to update cleanly, got merged=%q retained=%v", merged["g2"], retained["g2"])
	}
}

func fakeTLSConn(t *testing.T) *tls.Conn {
	t.Helper()
	c1, c2 := net.Pipe()
	t.Cleanup(func() {
		_ = c1.Close()
		_ = c2.Close()
	})
	return tls.Client(c1, &tls.Config{InsecureSkipVerify: true})
}

func TestGatewayAddrsAndCandidateCooldownOrder(t *testing.T) {
	c := NewClient(ClientOptions{})
	c.MajorNodeGroup = "g1"
	c.NodeGroups = map[string]NodeGroup{
		"g1": {
			WAN: []string{"119.78.254.241:441", "59.78.171.241:441"},
			LAN: []string{"10.13.90.147:441"},
		},
		"g2": {
			WAN: []string{"59.78.171.241:441"},
		},
	}
	c.BestNodes = map[string]string{"g1": "59.78.171.241:441"}

	wantAddrs := []string{"10.13.90.147:441", "119.78.254.241:441", "59.78.171.241:441"}
	if got := c.GatewayAddrs(); !reflect.DeepEqual(got, wantAddrs) {
		t.Fatalf("GatewayAddrs() = %v, want %v", got, wantAddrs)
	}

	wantOrder := []string{"59.78.171.241:441", "119.78.254.241:441", "10.13.90.147:441"}
	if got := c.candidateNodes("g1"); !reflect.DeepEqual(got, wantOrder) {
		t.Fatalf("candidateNodes(g1) = %v, want %v", got, wantOrder)
	}

	c.markNodeFailed("59.78.171.241:441")
	wantCooled := []string{"119.78.254.241:441", "10.13.90.147:441", "59.78.171.241:441"}
	if got := c.candidateNodes("g1"); !reflect.DeepEqual(got, wantCooled) {
		t.Fatalf("candidateNodes(g1) after cooldown = %v, want %v", got, wantCooled)
	}

	c.markNodeSucceeded("g1", "119.78.254.241:441")
	if got := c.BestNodes["g1"]; got != "119.78.254.241:441" {
		t.Fatalf("expected winner promotion to 119.78.254.241:441, got %q", got)
	}
}

func TestRaceDialTLSFastPrimaryDoesNotLaunchFallback(t *testing.T) {
	var calls atomic.Int32
	conn, winner, err := raceDialTLS(context.Background(), []string{"gw1:441", "gw2:441"}, nil, 150*time.Millisecond,
		func(ctx context.Context, addr string, _ *tls.Config) (*tls.Conn, error) {
			calls.Add(1)
			return fakeTLSConn(t), nil
		}, nil)
	if err != nil {
		t.Fatalf("raceDialTLS() error = %v", err)
	}
	_ = conn.Close()
	if winner != "gw1:441" {
		t.Fatalf("winner = %q, want gw1:441", winner)
	}
	if got := calls.Load(); got != 1 {
		t.Fatalf("calls = %d, want 1", got)
	}
}

func TestRaceDialTLSStaggeredFailoverWhenPrimaryHangs(t *testing.T) {
	var failed []string
	start := time.Now()
	conn, winner, err := raceDialTLS(context.Background(), []string{"slow:441", "fast:441"}, nil, 60*time.Millisecond,
		func(ctx context.Context, addr string, _ *tls.Config) (*tls.Conn, error) {
			if addr == "slow:441" {
				<-ctx.Done()
				return nil, ctx.Err()
			}
			return fakeTLSConn(t), nil
		}, func(addr string) { failed = append(failed, addr) })
	elapsed := time.Since(start)
	if err != nil {
		t.Fatalf("raceDialTLS() error = %v", err)
	}
	_ = conn.Close()
	if winner != "fast:441" {
		t.Fatalf("winner = %q, want fast:441", winner)
	}
	if len(failed) != 0 {
		t.Fatalf("cancelled slow dial should not be marked failed, got %v", failed)
	}
	if elapsed > 500*time.Millisecond {
		t.Fatalf("staggered failover took too long: %s", elapsed)
	}
}

func TestRaceDialTLSImmediateFailoverAndAllFailed(t *testing.T) {
	var failed []string
	start := time.Now()
	conn, winner, err := raceDialTLS(context.Background(), []string{"dead:441", "ok:441"}, nil, 2*time.Second,
		func(ctx context.Context, addr string, _ *tls.Config) (*tls.Conn, error) {
			if addr == "dead:441" {
				return nil, errors.New("connection refused")
			}
			return fakeTLSConn(t), nil
		}, func(addr string) { failed = append(failed, addr) })
	if err != nil {
		t.Fatalf("raceDialTLS() error = %v", err)
	}
	_ = conn.Close()
	if winner != "ok:441" || !reflect.DeepEqual(failed, []string{"dead:441"}) {
		t.Fatalf("winner=%q failed=%v", winner, failed)
	}
	if time.Since(start) > 500*time.Millisecond {
		t.Fatal("immediate failure should not wait for full stagger interval")
	}

	_, _, err = raceDialTLS(context.Background(), []string{"a:441", "b:441"}, nil, 20*time.Millisecond,
		func(ctx context.Context, addr string, _ *tls.Config) (*tls.Conn, error) {
			return nil, errors.New("boom")
		}, nil)
	if err == nil {
		t.Fatal("expected error when all gateways fail")
	}
}
