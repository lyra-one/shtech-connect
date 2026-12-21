package main

import (
	"bufio"
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"net"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"golang.org/x/term"

	"github.com/mythologyli/zju-connect/internal/shtech/autostart"
	"github.com/mythologyli/zju-connect/internal/shtech/cas"
	"github.com/mythologyli/zju-connect/internal/shtech/clash"
	"github.com/mythologyli/zju-connect/internal/shtech/config"
	"github.com/mythologyli/zju-connect/internal/shtech/cred"
	"github.com/mythologyli/zju-connect/internal/shtech/engine"
	"github.com/mythologyli/zju-connect/internal/shtech/obs"
	"github.com/mythologyli/zju-connect/internal/shtech/probe"
	"github.com/mythologyli/zju-connect/internal/shtech/runtime"
	"github.com/mythologyli/zju-connect/internal/shtech/sysproxy"
)

var (
	version   = "dev"
	commit    = "unknown"
	buildDate = "unknown"
)

func main() {
	os.Exit(run(os.Args[1:]))
}

func run(args []string) int {
	cmd := "start"
	if len(args) > 0 && !strings.HasPrefix(args[0], "-") {
		cmd = args[0]
		args = args[1:]
	}
	switch cmd {
	case "start":
		return cmdStart(args)
	case "status":
		return cmdStatus(args)
	case "stop":
		return cmdStop(args)
	case "doctor":
		return cmdDoctor(args)
	case "logs":
		return cmdLogs(args)
	case "login":
		return cmdLogin(args)
	case "logout":
		return cmdLogout(args)
	case "autostart":
		return cmdAutostart(args)
	case "export-clash-rules":
		return cmdExportClashRules(args)
	case "version", "-v", "--version":
		fmt.Printf("shtech-connect %s (commit=%s built=%s)\n", version, commit, buildDate)
		return 0
	case "help", "-h", "--help":
		printUsage()
		return 0
	default:
		fmt.Fprintf(os.Stderr, "Unknown command %q\n\n", cmd)
		printUsage()
		return 2
	}
}

func printUsage() {
	fmt.Println(`shtech-connect - ShanghaiTech aTrust single-binary CLI (based on zju-connect v1.3.1)

Usage:
  shtech-connect [start] [--proxy auto|global|off] [--debug] [--state-dir DIR]
  shtech-connect status [--json] [--state-dir DIR]
  shtech-connect stop [--state-dir DIR]
  shtech-connect doctor [--state-dir DIR]
  shtech-connect logs [--level warn] [--component node] [--since 1h] [--tail 50] [--json] [--path]
  shtech-connect login [--state-dir DIR]
  shtech-connect logout [--state-dir DIR]
  shtech-connect autostart on|off|status [--proxy auto|global|off]
  shtech-connect export-clash-rules [--output FILE] [--state-dir DIR]
  shtech-connect version`)
}

func cmdStart(args []string) int {
	fs := flag.NewFlagSet("start", flag.ContinueOnError)
	proxyFlag := fs.String("proxy", "", "System proxy policy: auto, global, or off")
	debugFlag := fs.Bool("debug", false, "Enable debug logging")
	stateDir := fs.String("state-dir", "", "Override state directory")
	if err := fs.Parse(args); err != nil {
		return 2
	}
	cfg, err := config.Load(*stateDir)
	if err != nil {
		fmt.Fprintf(os.Stderr, "[ERR] load config: %v\n", err)
		return 1
	}
	if *proxyFlag != "" {
		pm, err := config.ParseProxyMode(*proxyFlag)
		if err != nil {
			fmt.Fprintf(os.Stderr, "[ERR] %v\n", err)
			return 2
		}
		cfg.ProxyMode = pm
	}
	if *debugFlag {
		cfg.Debug = true
	}

	logger, err := obs.New(cfg.EventsLogFile(), os.Stdout, cfg.Debug)
	if err != nil {
		fmt.Fprintf(os.Stderr, "[ERR] init logger: %v\n", err)
		return 1
	}
	defer logger.Close()
	fmt.Printf("shtech-connect %s | log: %s (query: shtech-connect logs --level warn)\n", version, cfg.EventsLogFile())

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	eng := engine.New(cfg, logger, version)
	if err := eng.Run(ctx); err != nil {
		fmt.Fprintf(os.Stderr, "[ERR] %v\n", obs.Redact(err.Error()))
		fmt.Fprintf(os.Stderr, "Traceable log: %s\n", cfg.EventsLogFile())
		return 1
	}
	return 0
}

func cmdStatus(args []string) int {
	fs := flag.NewFlagSet("status", flag.ContinueOnError)
	asJSON := fs.Bool("json", false, "Output JSON")
	stateDir := fs.String("state-dir", "", "Override state directory")
	if err := fs.Parse(args); err != nil {
		return 2
	}
	cfg, err := config.Load(*stateDir)
	if err != nil {
		fmt.Fprintf(os.Stderr, "[ERR] load config: %v\n", err)
		return 1
	}
	res := probe.ProbeBoth(cfg.HTTPBind, cfg.SocksBind, cfg.ProbeTarget, 5*time.Second)
	var liveInfo *runtime.Info
	if info, err := runtime.ReadInfo(cfg.RuntimeFile()); err == nil {
		if queried, qerr := runtime.QueryStatus(info); qerr == nil {
			liveInfo = &queried
		} else {
			liveInfo = &info
		}
	}
	sp, _ := sysproxy.Current()
	exe, _ := os.Executable()
	cs := clash.Inspect(filepath.Base(exe))

	if *asJSON {
		payload := map[string]any{
			"probe":        res,
			"runtime":      liveInfo,
			"system_proxy": sp,
			"clash":        cs,
			"events_log":   cfg.EventsLogFile(),
		}
		enc := json.NewEncoder(os.Stdout)
		enc.SetIndent("", "  ")
		_ = enc.Encode(payload)
		if res.OK {
			return 0
		}
		return 1
	}

	fmt.Printf("Probe overall : %s (ok=%t)\n", res.Code, res.OK)
	fmt.Printf("  HTTP   %-16s %s (%dms)\n", cfg.HTTPBind, res.HTTP.Code, res.HTTP.LatencyMS)
	fmt.Printf("  SOCKS5 %-16s %s (%dms)\n", cfg.SocksBind, res.SOCKS5.Code, res.SOCKS5.LatencyMS)
	if liveInfo != nil {
		fmt.Printf("Daemon        : pid=%d state=%s version=%s\n", liveInfo.PID, liveInfo.State, liveInfo.Version)
		fmt.Printf("  Executable  : %s\n", liveInfo.Executable)
		fmt.Printf("  Proxy mode  : %s | Virtual IP: %s\n", liveInfo.ProxyMode, liveInfo.VirtualIP)
		if liveInfo.Nodes != nil {
			major := liveInfo.Nodes.BestNodes[liveInfo.Nodes.MajorGroup]
			if major != "" {
				fmt.Printf("  Major node  : %s (probed=%s)\n", major, liveInfo.Nodes.LastProbeAt.Format("15:04:05"))
			} else if len(liveInfo.Nodes.BestNodes) > 0 {
				var pairs []string
				for g, n := range liveInfo.Nodes.BestNodes {
					pairs = append(pairs, g+"="+n)
				}
				fmt.Printf("  Active nodes: %s (probed=%s)\n", strings.Join(pairs, ", "), liveInfo.Nodes.LastProbeAt.Format("15:04:05"))
			} else {
				fmt.Printf("  Active nodes: none (probed=%s)\n", liveInfo.Nodes.LastProbeAt.Format("15:04:05"))
			}
			for g, kept := range liveInfo.Nodes.Retained {
				if kept {
					fmt.Printf("  [WARN] Node group %s is retaining stale node due to probe failure\n", g)
				}
			}
		}
		if liveInfo.LastError != "" {
			fmt.Printf("  Last error  : %s (%s)\n", liveInfo.LastError, liveInfo.LastErrorAt.Format(time.RFC3339))
		}
	} else {
		fmt.Println("Daemon        : not running (no active runtime.json)")
	}
	fmt.Printf("System proxy  : enabled=%t server=%q\n", sp.Enabled, sp.Server)
	fmt.Printf("Clash         : %s\n", cs.Summary)
	fmt.Printf("Events log    : %s\n", cfg.EventsLogFile())
	if res.OK {
		return 0
	}
	return 1
}

func cmdStop(args []string) int {
	fs := flag.NewFlagSet("stop", flag.ContinueOnError)
	stateDir := fs.String("state-dir", "", "Override state directory")
	if err := fs.Parse(args); err != nil {
		return 2
	}
	cfg, err := config.Load(*stateDir)
	if err != nil {
		fmt.Fprintf(os.Stderr, "[ERR] load config: %v\n", err)
		return 1
	}
	info, err := runtime.ReadInfo(cfg.RuntimeFile())
	if err != nil {
		if restored, rerr := sysproxy.Restore(cfg.PrevProxyFile()); rerr == nil && restored {
			fmt.Println("Restored previous system proxy state.")
		}
		fmt.Println("No running shtech-connect instance found.")
		return 0
	}
	if err := runtime.RequestShutdown(info); err != nil {
		fmt.Fprintf(os.Stderr, "[WARN] control shutdown failed (%v); stale runtime.json may remain\n", err)
		return 1
	}
	fmt.Printf("Shutdown requested for PID %d.\n", info.PID)
	return 0
}

func cmdDoctor(args []string) int {
	fs := flag.NewFlagSet("doctor", flag.ContinueOnError)
	stateDir := fs.String("state-dir", "", "Override state directory")
	if err := fs.Parse(args); err != nil {
		return 2
	}
	cfg, err := config.Load(*stateDir)
	if err != nil {
		fmt.Fprintf(os.Stderr, "[FAIL] config: %v\n", err)
		return 1
	}
	failures := 0
	report := func(status, name, detail string) {
		fmt.Printf("[%-4s] %-18s %s\n", status, name, detail)
		if status == "FAIL" {
			failures++
		}
	}

	report("PASS", "state_dir", cfg.StateDir)
	if c, err := cred.Load(cfg.StateDir); err == nil {
		report("PASS", "credentials", "configured via "+c.Source)
	} else {
		report("WARN", "credentials", "not saved yet (run 'shtech-connect login')")
	}

	checkTCP := func(name, addr string) {
		start := time.Now()
		conn, err := net.DialTimeout("tcp", addr, 4*time.Second)
		if err != nil {
			report("FAIL", name, fmt.Sprintf("%s unreachable: %v", addr, err))
			return
		}
		_ = conn.Close()
		report("PASS", name, fmt.Sprintf("%s reachable (%dms)", addr, time.Since(start).Milliseconds()))
	}
	checkTCP("vpn_gateway_ip", net.JoinHostPort(cfg.GatewayFallbackIP, "443"))
	checkTCP("fallback_dns", net.JoinHostPort(cfg.SecondaryDNS, "53"))

	client := &http.Client{Timeout: 4 * time.Second, Transport: &http.Transport{Proxy: nil}}
	if resp, err := client.Get(cas.BaseURL + "/authserver/login"); err != nil {
		report("WARN", "ids_cas", fmt.Sprintf("direct check failed: %v", err))
	} else {
		_ = resp.Body.Close()
		report("PASS", "ids_cas", fmt.Sprintf("HTTP %d", resp.StatusCode))
	}

	exe, _ := os.Executable()
	cs := clash.Inspect(filepath.Base(exe))
	if cs.Running && (!cs.HasAuthCIDR || !cs.HasVPNRule || !cs.HasIDSRule) {
		report("WARN", "clash", cs.Summary)
	} else {
		report("PASS", "clash", cs.Summary)
	}

	if sp, err := sysproxy.Current(); err == nil {
		report("PASS", "system_proxy", fmt.Sprintf("enabled=%t server=%q", sp.Enabled, sp.Server))
	}
	res := probe.ProbeBoth(cfg.HTTPBind, cfg.SocksBind, cfg.ProbeTarget, 4*time.Second)
	if res.OK {
		report("PASS", "tunnel_probe", fmt.Sprintf("HTTP %dms / SOCKS5 %dms", res.HTTP.LatencyMS, res.SOCKS5.LatencyMS))
	} else {
		report("WARN", "tunnel_probe", fmt.Sprintf("%s (http=%s socks5=%s)", res.Code, res.HTTP.Message, res.SOCKS5.Message))
	}
	if _, err := os.Stat(cfg.EventsLogFile()); err == nil {
		report("PASS", "events_log", cfg.EventsLogFile())
	} else {
		report("WARN", "events_log", "no events logged yet")
	}
	if failures > 0 {
		return 1
	}
	return 0
}

func cmdLogs(args []string) int {
	fs := flag.NewFlagSet("logs", flag.ContinueOnError)
	level := fs.String("level", "", "Minimum level (dbg|info|warn|err)")
	component := fs.String("component", "", "Filter component (cas|dns|node|probe|proxy|clash|engine|socks5|http|keepalive)")
	sinceStr := fs.String("since", "", "Time window (e.g. 30m, 2h)")
	tail := fs.Int("tail", 50, "Show last N matching events")
	asJSON := fs.Bool("json", false, "Output raw JSON lines")
	printPath := fs.Bool("path", false, "Print events.jsonl path and exit")
	stateDir := fs.String("state-dir", "", "Override state directory")
	if err := fs.Parse(args); err != nil {
		return 2
	}
	cfg, err := config.Load(*stateDir)
	if err != nil {
		fmt.Fprintf(os.Stderr, "[ERR] load config: %v\n", err)
		return 1
	}
	if *printPath {
		fmt.Println(cfg.EventsLogFile())
		return 0
	}
	var since time.Duration
	if *sinceStr != "" {
		d, err := time.ParseDuration(*sinceStr)
		if err != nil {
			fmt.Fprintf(os.Stderr, "[ERR] invalid --since %q: %v\n", *sinceStr, err)
			return 2
		}
		since = d
	}
	events, err := obs.ReadEvents(cfg.EventsLogFile(), obs.Query{
		MinLevel:  *level,
		Component: *component,
		Since:     since,
		Tail:      *tail,
	})
	if err != nil {
		fmt.Fprintf(os.Stderr, "[ERR] read logs: %v\n", err)
		return 1
	}
	for _, ev := range events {
		if *asJSON {
			b, _ := json.Marshal(ev)
			fmt.Println(string(b))
			continue
		}
		extra := ""
		if ev.Err != "" {
			extra += fmt.Sprintf(" err=%q", ev.Err)
		}
		if ev.DurationMS != nil {
			extra += fmt.Sprintf(" dur=%dms", *ev.DurationMS)
		}
		if ev.TraceID != "" {
			extra += fmt.Sprintf(" trace=%s", ev.TraceID)
		}
		fmt.Printf("%s [%s] [%s] %s%s\n", ev.TS, ev.Level, ev.Component, ev.Msg, extra)
	}
	return 0
}

func cmdLogin(args []string) int {
	fs := flag.NewFlagSet("login", flag.ContinueOnError)
	stateDir := fs.String("state-dir", "", "Override state directory")
	if err := fs.Parse(args); err != nil {
		return 2
	}
	cfg, err := config.Load(*stateDir)
	if err != nil {
		fmt.Fprintf(os.Stderr, "[ERR] load config: %v\n", err)
		return 1
	}
	reader := bufio.NewReader(os.Stdin)
	fmt.Print("ShanghaiTech username: ")
	username, err := reader.ReadString('\n')
	if err != nil {
		return 1
	}
	username = strings.TrimSpace(username)
	fmt.Print("ShanghaiTech password (hidden): ")
	pwBytes, err := term.ReadPassword(int(os.Stdin.Fd()))
	fmt.Println()
	if err != nil {
		fmt.Fprintf(os.Stderr, "[ERR] read password: %v\n", err)
		return 1
	}
	location, err := cred.Save(cfg.StateDir, username, string(pwBytes))
	if err != nil {
		fmt.Fprintf(os.Stderr, "[ERR] save credentials: %v\n", err)
		return 1
	}
	fmt.Printf("Saved credentials securely (%s).\n", location)
	return 0
}

func cmdLogout(args []string) int {
	fs := flag.NewFlagSet("logout", flag.ContinueOnError)
	stateDir := fs.String("state-dir", "", "Override state directory")
	if err := fs.Parse(args); err != nil {
		return 2
	}
	cfg, err := config.Load(*stateDir)
	if err != nil {
		fmt.Fprintf(os.Stderr, "[ERR] load config: %v\n", err)
		return 1
	}
	removed, err := cred.Delete(cfg.StateDir)
	if err != nil {
		fmt.Fprintf(os.Stderr, "[ERR] delete credentials: %v\n", err)
		return 1
	}
	if removed {
		fmt.Println("Deleted saved credentials.")
	} else {
		fmt.Println("No saved credentials found.")
	}
	return 0
}

func cmdAutostart(args []string) int {
	if len(args) == 0 {
		fmt.Fprintln(os.Stderr, "Usage: shtech-connect autostart on|off|status [--proxy auto|global|off]")
		return 2
	}
	action := args[0]
	fs := flag.NewFlagSet("autostart", flag.ContinueOnError)
	proxyFlag := fs.String("proxy", "auto", "System proxy mode for autostart: auto, global, or off")
	if err := fs.Parse(args[1:]); err != nil {
		return 2
	}
	switch action {
	case "on":
		pm, err := config.ParseProxyMode(*proxyFlag)
		if err != nil {
			fmt.Fprintf(os.Stderr, "[ERR] %v\n", err)
			return 2
		}
		exe, err := os.Executable()
		if err != nil {
			fmt.Fprintf(os.Stderr, "[ERR] locate executable: %v\n", err)
			return 1
		}
		st, err := autostart.Enable(exe, pm)
		if err != nil {
			fmt.Fprintf(os.Stderr, "[ERR] enable autostart: %v\n", err)
			return 1
		}
		fmt.Printf("Autostart enabled: %s (%s)\n", st.Target, st.Command)
		return 0
	case "off":
		removed, err := autostart.Disable()
		if err != nil {
			fmt.Fprintf(os.Stderr, "[ERR] disable autostart: %v\n", err)
			return 1
		}
		if removed {
			fmt.Println("Autostart disabled.")
		} else {
			fmt.Println("Autostart was not enabled.")
		}
		return 0
	case "status":
		st, err := autostart.GetStatus()
		if err != nil {
			fmt.Fprintf(os.Stderr, "[ERR] autostart status: %v\n", err)
			return 1
		}
		fmt.Printf("Autostart enabled=%t target=%s command=%s\n", st.Enabled, st.Target, st.Command)
		return 0
	default:
		fmt.Fprintf(os.Stderr, "Unknown autostart action %q (want on, off, or status)\n", action)
		return 2
	}
}

func cmdExportClashRules(args []string) int {
	fs := flag.NewFlagSet("export-clash-rules", flag.ContinueOnError)
	output := fs.String("output", "", "Write YAML to file (stdout if omitted)")
	stateDir := fs.String("state-dir", "", "Override state directory")
	if err := fs.Parse(args); err != nil {
		return 2
	}
	cfg, err := config.Load(*stateDir)
	if err != nil {
		fmt.Fprintf(os.Stderr, "[ERR] load config: %v\n", err)
		return 1
	}
	raw, err := os.ReadFile(engine.DomainsCacheFile(cfg.StateDir))
	if err != nil {
		fmt.Fprintf(os.Stderr, "[ERR] no cached domains list yet (%s); start shtech-connect once first.\n", engine.DomainsCacheFile(cfg.StateDir))
		return 1
	}
	var domains []string
	if err := json.Unmarshal(raw, &domains); err != nil {
		fmt.Fprintf(os.Stderr, "[ERR] parse domains cache: %v\n", err)
		return 1
	}
	yamlOut := clash.ExportRuleProvider(domains)
	if *output == "" {
		fmt.Print(yamlOut)
		return 0
	}
	if err := os.WriteFile(*output, []byte(yamlOut), 0o644); err != nil {
		fmt.Fprintf(os.Stderr, "[ERR] write %s: %v\n", *output, err)
		return 1
	}
	fmt.Printf("Exported %d domains to %s\n", len(domains), *output)
	return 0
}
