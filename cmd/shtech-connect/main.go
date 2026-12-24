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
	"runtime/debug"
	"strings"
	"syscall"
	"time"

	"golang.org/x/term"

	atrustclient "github.com/mythologyli/zju-connect/client/atrust"
	"github.com/mythologyli/zju-connect/internal/shtech/autostart"
	"github.com/mythologyli/zju-connect/internal/shtech/cas"
	"github.com/mythologyli/zju-connect/internal/shtech/clash"
	"github.com/mythologyli/zju-connect/internal/shtech/config"
	"github.com/mythologyli/zju-connect/internal/shtech/cred"
	"github.com/mythologyli/zju-connect/internal/shtech/daemon"
	"github.com/mythologyli/zju-connect/internal/shtech/dnsfallback"
	"github.com/mythologyli/zju-connect/internal/shtech/engine"
	"github.com/mythologyli/zju-connect/internal/shtech/installer"
	"github.com/mythologyli/zju-connect/internal/shtech/obs"
	"github.com/mythologyli/zju-connect/internal/shtech/pac"
	"github.com/mythologyli/zju-connect/internal/shtech/probe"
	"github.com/mythologyli/zju-connect/internal/shtech/proxyguard"
	"github.com/mythologyli/zju-connect/internal/shtech/runtime"
	"github.com/mythologyli/zju-connect/internal/shtech/sysproxy"
	"github.com/mythologyli/zju-connect/internal/shtech/ui"
	"github.com/mythologyli/zju-connect/internal/shtech/updater"
)

var (
	version    = "dev"
	commit     = "unknown"
	buildDate  = "unknown"
	pauseCheck = ownsStandaloneConsole
)

func main() {
	if exe, err := os.Executable(); err == nil {
		updater.CleanupOld(exe)
	}
	exitCode := 0
	var lastLogPath string
	defer func() {
		if r := recover(); r != nil {
			fmt.Fprintf(os.Stderr, "\n[ERR] 程序发生未预期异常：%v\n%s\n", obs.Redact(fmt.Sprint(r)), obs.Redact(string(debug.Stack())))
			if lastLogPath == "" {
				if cfg, err := config.Load(""); err == nil {
					lastLogPath = cfg.EventsLogFile()
				}
			}
			waitExitIfStandalone(2, lastLogPath)
			os.Exit(2)
		}
		os.Exit(exitCode)
	}()
	exitCode, lastLogPath = runWithLogPath(os.Args[1:])
}

func waitExitIfStandalone(exitCode int, logPath string) {
	if exitCode == 0 || !pauseCheck() {
		return
	}
	fmt.Fprintf(os.Stderr, "\n[提示] 程序因上述错误已停止（退出码 %d），窗口已保留便于查看。\n", exitCode)
	if logPath != "" {
		fmt.Fprintf(os.Stderr, "[提示] 可追溯日志文件：%s\n", logPath)
	}
	fmt.Fprint(os.Stderr, "按回车键关闭窗口...")
	_, _ = bufio.NewReader(os.Stdin).ReadString('\n')
}

func currentCLI() (cmd string, exePath string, inPath bool) {
	exePath, _ = os.Executable()
	cmd, inPath = ui.InvokeCommand(exePath)
	return cmd, exePath, inPath
}

func formatStartErrorHint(errMsg string) string {
	return formatStartErrorHintWithCmd(errMsg, "shtech-connect")
}

func formatStartErrorHintWithCmd(errMsg, cli string) string {
	if cli == "" {
		cli = "shtech-connect"
	}
	switch {
	case strings.Contains(errMsg, "CAPTCHA_REQUIRED"):
		return strings.Join([]string{
			"处理步骤：",
			"  1. 先在浏览器打开上方 https://ids.shanghaitech.edu.cn/... 链接并完成一次图形验证码登录。",
			fmt.Sprintf("  2. 确认账号密码无误后，再重新运行 %s（请勿短时间连续重试）。", cli),
		}, "\n")
	case strings.Contains(errMsg, "CAS_AUTH_FAILED"):
		return strings.Join([]string{
			"处理步骤：",
			"  1. 先在浏览器打开 https://ids.shanghaitech.edu.cn 确认学号与密码正确且未锁定。",
			fmt.Sprintf("  2. 如曾保存旧凭据，运行 %s logout 清除后再运行 %s login。", cli, cli),
			fmt.Sprintf("  3. 重新启动 %s start --proxy auto。", cli),
		}, "\n")
	case strings.Contains(errMsg, "AUTH_NO_CREDENTIALS"):
		return strings.Join([]string{
			"处理步骤：",
			fmt.Sprintf("  1. 运行 %s login 保存学号与密码，或在终端交互运行 %s start。", cli, cli),
			"  2. 自动化/Linux 环境也可设置环境变量 SHTECH_USERNAME / SHTECH_PASSWORD。",
		}, "\n")
	case strings.Contains(errMsg, "already running"):
		return strings.Join([]string{
			"处理步骤：",
			fmt.Sprintf("  1. 运行 %s status 查看当前运行实例。", cli),
			fmt.Sprintf("  2. 如需重启，先运行 %s stop 再启动。", cli),
		}, "\n")
	default:
		return strings.Join([]string{
			"处理步骤：",
			fmt.Sprintf("  1. 运行 %s doctor 逐项检查网关、DNS、凭据与 Clash 规则。", cli),
			fmt.Sprintf("  2. 运行 %s logs --level warn --tail 50 查看详细错误记录。", cli),
		}, "\n")
	}
}

func isLiveHealthy(live runtime.Info, res probe.DualResult) bool {
	return live.State == string(engine.StateHealthy) && res.OK
}

func printLiveDiagnostic(th ui.Theme, live runtime.Info, res probe.DualResult, sp sysproxy.State, cs clash.Status, logPath string) {
	okText := "异常"
	if res.OK {
		okText = "正常"
	}
	fmt.Printf("  隧道实测：%s（%s） | HTTP %s%s | SOCKS5 %s%s\n",
		th.StateText(string(res.Code)), th.StateText(okText),
		th.StateText(string(res.HTTP.Code)), th.Dim(fmt.Sprintf("(%dms)", res.HTTP.LatencyMS)),
		th.StateText(string(res.SOCKS5.Code)), th.Dim(fmt.Sprintf("(%dms)", res.SOCKS5.LatencyMS)))
	if !res.HTTP.OK || !res.SOCKS5.OK {
		fmt.Printf("  通道详情：HTTP=%s | SOCKS5=%s\n", res.HTTP.Message, res.SOCKS5.Message)
	}
	proxyPart := fmt.Sprintf("全局=%v %q", sp.Enabled, sp.Server)
	if sp.AutoConfigURL != "" && !sp.Enabled {
		proxyPart = "PAC=" + sp.AutoConfigURL
	}
	fmt.Printf("  本地代理：HTTP %s | SOCKS5 %s | %s\n", th.URL("http://"+live.HTTPBind), th.URL("socks5://"+live.SocksBind), th.Dim(proxyPart))
	if live.VirtualIP != "" || (live.Nodes != nil && len(live.Nodes.BestNodes) > 0) {
		var nodeText string
		if live.Nodes != nil && len(live.Nodes.BestNodes) > 0 {
			major := live.Nodes.BestNodes[live.Nodes.MajorGroup]
			if major != "" {
				nodeText = major
			} else {
				for _, n := range live.Nodes.BestNodes {
					nodeText = n
					break
				}
			}
		}
		fmt.Printf("  虚拟 IP ：%s | 节点：%s\n", th.Info(live.VirtualIP), th.URL(nodeText))
	}
	clashText := cs.Summary
	if cs.Running && !cs.SplitRulesOK() {
		clashText = th.Warn(cs.Summary)
	}
	fmt.Printf("  Clash   ：%s\n", clashText)
	fmt.Printf("  日志文件：%s\n", th.Path(logPath))
}

func handleBrowserRoutingAndClash(th, eth ui.Theme, cfg config.Config, cli string, mode config.ProxyMode, sp sysproxy.State, cs clash.Status, interactive bool, logger *obs.Logger) bool {
	if mode == config.ProxyModeAuto && cs.Running && !cs.SplitRulesOK() {
		candidates := clash.ScriptCandidates()
		if len(candidates) == 0 {
			suggestedPath := filepath.Join(cfg.StateDir, "clash-script.suggested.js")
			_ = os.WriteFile(suggestedPath, []byte(clash.RenderScript("", cfg.SocksBind)), 0o644)
			fmt.Printf("\n%s 检测到 Clash 正在运行但缺少校园网/科研期刊分流规则，且未定位到 Clash Verge Rev profiles 目录。\n", th.LevelTag("WARN"))
			fmt.Printf("  已生成完整分流脚本至 %s，请导入 Clash 后刷新；或改用 %s。\n", th.Path(suggestedPath), th.Cmd(cli+" start --proxy pac"))
			return true
		}
		targetPath := candidates[0]
		for _, p := range candidates {
			if _, err := os.Stat(p); err == nil {
				targetPath = p
				break
			}
		}
		existingBytes, readErr := os.ReadFile(targetPath)
		existing := ""
		if readErr == nil {
			existing = string(existingBytes)
		} else if !os.IsNotExist(readErr) {
			fmt.Fprintf(os.Stderr, "\n%s 读取 Clash Script.js 失败（%s）：%v\n", eth.LevelTag("WARN"), targetPath, readErr)
			return true
		}
		updated, changed, action, patchErr := clash.PatchOrCreateScript(existing, "", cfg.SocksBind)
		if patchErr != nil {
			suggestedPath := filepath.Join(cfg.StateDir, "clash-script.suggested.js")
			_ = os.WriteFile(suggestedPath, []byte(clash.RenderScript("", cfg.SocksBind)), 0o644)
			fmt.Printf("\n%s 检测到你有自定义 Script.js，为避免覆盖未自动修改。\n", th.LevelTag("WARN"))
			fmt.Printf("  已将完整分流片段写入 %s，合并到 %s 后刷新 Clash Verge Rev 即可；或改用 %s。\n",
				th.Path(suggestedPath), th.Path(targetPath), th.Cmd(cli+" start --proxy pac"))
			return true
		}
		if !changed {
			fmt.Printf("\n%s Clash 的 Script.js 已包含分流规则，但尚未生效到 clash-verge.yaml。\n", th.LevelTag("WARN"))
			fmt.Printf("  请在 Clash Verge Rev 中点击刷新/重启使规则生效；若不用 Clash 接管可改用 %s。\n", th.Cmd(cli+" start --proxy pac"))
			return true
		}
		if !interactive {
			fmt.Printf("\n%s 检测到 Clash 正在运行但缺少校园网/科研期刊分流规则（浏览器不会自动走 VPN）。\n", th.LevelTag("WARN"))
			fmt.Printf("  请在终端直接运行 %s 一键备份并写入 Script.js，或改用 %s。\n", th.Cmd(cli), th.Cmd(cli+" start --proxy pac"))
			return true
		}
		desc := "创建"
		if action == "upgrade_generated" {
			desc = "备份并升级（补齐 10.19.0.0/16 与科研期刊规则）"
		} else if action == "patch_legacy" {
			desc = "备份并补齐"
		}
		fmt.Printf("\n%s 检测到 Clash 正在运行且缺少校园网/科研期刊分流规则（浏览器不会自动走 VPN）。\n", th.LevelTag("WARN"))
		fmt.Printf("  是否立即%s %s？[Y/n]：", desc, th.Path(targetPath))
		ans, _ := bufio.NewReader(os.Stdin).ReadString('\n')
		ans = strings.ToLower(strings.TrimSpace(ans))
		if ans != "" && ans != "y" && ans != "yes" {
			fmt.Printf("  %s\n", th.Dim(fmt.Sprintf("已跳过；随时再运行 %s 即可重新配置，或改用 %s start --proxy pac。", cli, cli)))
			return true
		}
		if err := os.MkdirAll(filepath.Dir(targetPath), 0o755); err != nil {
			fmt.Fprintf(os.Stderr, "%s 创建目录失败：%v\n", eth.LevelTag("ERR"), err)
			return true
		}
		backupPath := ""
		if existing != "" {
			backupPath = fmt.Sprintf("%s.bak-%s", targetPath, time.Now().Format("20060102-150405"))
			if err := os.WriteFile(backupPath, existingBytes, 0o644); err != nil {
				fmt.Fprintf(os.Stderr, "%s 备份 %s 失败：%v\n", eth.LevelTag("ERR"), backupPath, err)
				return true
			}
		}
		if err := os.WriteFile(targetPath, []byte(updated), 0o644); err != nil {
			fmt.Fprintf(os.Stderr, "%s 写入 %s 失败：%v\n", eth.LevelTag("ERR"), targetPath, err)
			return true
		}
		if logger != nil {
			logger.Info("clash", "script_applied",
				fmt.Sprintf("已通过 shtech-connect 更新 Script.js（action=%s path=%s backup=%s）", action, targetPath, backupPath))
		}
		fmt.Printf("  %s 已写入 %s（操作：%s）\n", th.LevelTag("OK"), th.Path(targetPath), action)
		if backupPath != "" {
			fmt.Printf("  原文件备份：%s\n", th.Path(backupPath))
		}
		fmt.Println("  下一步：请在 Clash Verge Rev 中重启或刷新订阅，分流规则即刻生效。")
		return true
	}
	if (mode == config.ProxyModeAuto || mode == config.ProxyModePAC) && !cs.Running && sp.AutoConfigURL == "" && !sp.Enabled {
		fmt.Printf("\n%s 系统 PAC 代理未生效，浏览器当前不会走 shtech-connect！\n", th.LevelTag("WARN"))
		fmt.Printf("  排查：运行 %s 或显式尝试 %s / %s\n",
			th.Cmd(cli+" logs --component proxy --tail 10"), th.Cmd(cli+" start --proxy pac"), th.Cmd(cli+" start --proxy global"))
		return true
	}
	return false
}

func run(args []string) int {
	code, _ := runWithLogPath(args)
	return code
}

func runWithLogPath(args []string) (int, string) {
	cmd := "start"
	if len(args) > 0 && !strings.HasPrefix(args[0], "-") {
		cmd = args[0]
		args = args[1:]
	}
	switch cmd {
	case "start":
		return cmdStartWithLogPath(args)
	case "status":
		return cmdStatus(args), ""
	case "stop":
		return cmdStop(args), ""
	case "doctor":
		return cmdDoctor(args), ""
	case "logs":
		return cmdLogs(args), ""
	case "login":
		return cmdLogin(args), ""
	case "logout":
		return cmdLogout(args), ""
	case "trust":
		return cmdTrust(args), ""
	case "autostart":
		return cmdAutostart(args), ""
	case "export-clash-rules":
		return cmdExportClashRules(args), ""
	case "pac":
		return cmdPAC(args), ""
	case "install":
		return cmdInstall(args), ""
	case "uninstall":
		return cmdUninstall(args), ""
	case "update":
		return cmdUpdate(args), ""
	case "proxy-guard":
		return cmdProxyGuard(args), ""
	case "version", "-v", "--version":
		th := ui.Stdout()
		fmt.Printf("%s %s %s\n", th.Brand("shtech-connect"), th.Accent(version), th.Dim(fmt.Sprintf("(提交=%s 构建=%s)", commit, buildDate)))
		return 0, ""
	case "help", "-h", "--help":
		printUsage()
		return 0, ""
	default:
		fmt.Fprintf(os.Stderr, "未知命令：%q\n\n", cmd)
		printUsage()
		return 2, ""
	}
}

func printUsage() {
	th := ui.Stdout()
	cli, exePath, inPath := currentCLI()
	fmt.Print(th.Banner(version, "上海科技大学 aTrust 单文件 CLI（基于 zju-connect v1.3.1）"))
	if hint := ui.CurrentPathHint(exePath, inPath); hint != "" {
		fmt.Println(th.Dim(hint))
		fmt.Println()
	}
	fmt.Println(th.Key("首次使用步骤："))
	fmt.Printf("  %s %s  — 加密保存学号与密码（Windows DPAPI / macOS Keychain）\n", th.Accent("1."), th.Cmd(cli+" login"))
	fmt.Printf("  %s %s  — 鉴权后转入后台无窗常驻（加 --foreground 可前台运行）\n", th.Accent("2."), th.Cmd(cli+" start --proxy auto"))
	fmt.Printf("  %s %s  — 查看隧道、节点、代理与 Clash 状态\n", th.Accent("3."), th.Cmd(cli+" status"))
	fmt.Printf("  %s %s  — 优雅停止并自动恢复先前系统代理\n\n", th.Accent("4."), th.Cmd(cli+" stop"))

	fmt.Println(th.Key("命令参考："))
	cmds := [][2]string{
		{"[start] [--proxy auto|pac|global|off] [--foreground] [--debug] [--no-pause] [--no-update-check] [--state-dir DIR]", "前台鉴权后后台常驻（auto 默认使用 PAC 分流，global 才启用全局代理）"},
		{"status [--json] [--state-dir DIR]", "实测 HTTP/SOCKS5 隧道，查看进程、节点、虚拟 IP 与 Clash 状态"},
		{"stop [--state-dir DIR]", "优雅停止后台实例，并自动恢复先前的系统代理或 PAC 设置"},
		{"doctor [--state-dir DIR]", "一键体检网关、DNS、CAS 登录页、Clash 规则、凭据与日志"},
		{"pac [--print] [--output FILE] [--json] [--state-dir DIR]", "查看分流 PAC 规则汇总（校园网 IP、上科大与科研期刊域名），或导出 proxy.pac"},
		{"logs [--level warn] [--component node] [--since 1h] [--tail 50] [--json] [--path]", "查询结构化日志（events.jsonl），或仅打印日志文件路径"},
		{"login [--state-dir DIR]", "加密保存上科大学号与密码至系统凭据库"},
		{"logout [--state-dir DIR]", "清除系统凭据库中保存的账号密码"},
		{"trust status|bind|unbind [--state-dir DIR]", "查看授信设备状态，或绑定/解绑当前设备（减少短信验证）"},
		{"autostart on|off|status [--proxy auto|pac|global|off]", "管理开机登录自启（免管理员权限）"},
		{"export-clash-rules [--include-academic] [--output FILE] [--state-dir DIR]", "导出服务端域名清单（可选附带内置科研期刊）为 Clash rule-provider YAML"},
		{"install", "安装至用户目录（免管理员）并安全加入用户 PATH（Windows 新开 PowerShell 生效）"},
		{"uninstall", "从用户 PATH 移除并删除已安装的可执行文件"},
		{"update [--check] [--yes]", "从 GitHub Releases 检查并下载校验 SHA256 后自动更新"},
		{"version", "显示版本与构建信息"},
		{"help", "显示本帮助信息"},
	}
	for _, c := range cmds {
		fmt.Printf("  %s %s\n      %s\n", th.Brand("shtech-connect"), th.Cmd(c[0]), th.Dim(c[1]))
	}
}

func cmdStart(args []string) int {
	code, _ := cmdStartWithLogPath(args)
	return code
}

func cmdStartWithLogPath(args []string) (int, string) {
	fs := flag.NewFlagSet("start", flag.ContinueOnError)
	proxyFlag := fs.String("proxy", "", "系统代理策略：auto（默认 PAC 分流）/ pac / global（全局）/ off")
	foreground := fs.Bool("foreground", false, "在前台持续运行（默认鉴权后转入后台无窗常驻）")
	daemonChild := fs.Bool("daemon-child", false, "内部参数：作为脱离控制台的后台守护进程运行")
	debugFlag := fs.Bool("debug", false, "启用调试日志")
	noPause := fs.Bool("no-pause", false, "出错退出时不等待回车（适用于脚本或非交互环境）")
	noUpdateCheck := fs.Bool("no-update-check", false, "跳过启动时的后台更新检查")
	stateDir := fs.String("state-dir", "", "覆盖状态目录路径")
	if err := fs.Parse(args); err != nil {
		return 2, ""
	}
	if *daemonChild {
		*noPause = true
		*noUpdateCheck = true
	}
	cfg, err := config.Load(*stateDir)
	if err != nil {
		if !*daemonChild {
			fmt.Fprintf(os.Stderr, "[ERR] 读取配置失败：%v\n", err)
			if !*noPause {
				waitExitIfStandalone(1, "")
			}
		}
		return 1, ""
	}
	logPath := cfg.EventsLogFile()
	if *proxyFlag != "" {
		pm, err := config.ParseProxyMode(*proxyFlag)
		if err != nil {
			if !*daemonChild {
				fmt.Fprintf(os.Stderr, "[ERR] 代理模式无效：%v\n", err)
				if !*noPause {
					waitExitIfStandalone(2, logPath)
				}
			}
			return 2, logPath
		}
		cfg.ProxyMode = pm
	}
	if *debugFlag {
		cfg.Debug = true
	}

	var consoleOut *os.File = os.Stdout
	if *daemonChild {
		consoleOut = nil
	}
	logger, err := obs.New(logPath, consoleOut, cfg.Debug)
	if err != nil {
		if !*daemonChild {
			fmt.Fprintf(os.Stderr, "[ERR] 初始化日志失败：%v\n", err)
			if !*noPause {
				waitExitIfStandalone(1, logPath)
			}
		}
		return 1, logPath
	}
	defer logger.Close()

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	if *daemonChild {
		installConsoleCloseHandler(func() {
			stop()
			_, _ = proxyguard.RestoreTargetIfOrphaned(cfg.PrevProxyFile(), cfg.HTTPBind, "http://"+cfg.PACBind+"/proxy.pac", 0, sysproxy.Current, sysproxy.Restore, sysproxy.DisableTargetIfMatches)
		})
		eng := engine.New(cfg, logger, version)
		if err := eng.Run(ctx); err != nil {
			logger.Error("engine", "daemon_exit_error", obs.Redact(err.Error()))
			return 1, logPath
		}
		return 0, logPath
	}

	th := ui.Stdout()
	eth := ui.Stderr()
	cli, exePathHint, inPath := currentCLI()
	fmt.Print(th.Banner(version, "上海科技大学 aTrust 单文件 CLI"))
	if *foreground {
		fmt.Print(th.StartGuideWithCmd(cli, cfg.HTTPBind, cfg.SocksBind, string(cfg.ProxyMode), logPath))
		if hint := ui.CurrentPathHint(exePathHint, inPath); hint != "" {
			fmt.Println(th.Dim(hint))
		}
	} else {
		fmt.Printf("%s %s（完成后将转入后台无窗常驻；前台模式加 %s）\n",
			th.Info("[INFO]"), th.Dim("日志文件："+logPath), th.Cmd("--foreground"))
	}
	if installedExe := maybePromptInstall(cfg, cli, exePathHint, inPath, *noPause); installedExe != "" {
		exePathHint = installedExe
	}

	type updateResult struct {
		info updater.Info
		err  error
	}
	var updateCh chan updateResult
	if cfg.CheckUpdates && !*noUpdateCheck && version != "dev" && !strings.HasPrefix(version, "dev-") {
		updateCh = make(chan updateResult, 1)
		go func() {
			uctx, ucancel := context.WithTimeout(context.Background(), 5*time.Second)
			defer ucancel()
			info, uerr := updater.NewClient().CheckLatest(uctx, version)
			if uerr != nil {
				logger.Warn("updater", "update_check_failed", fmt.Sprintf("检查更新失败：%s", uerr.Error()))
			} else if info.HasUpdate {
				logger.Info("updater", "update_available",
					fmt.Sprintf("发现新版本 %s（当前 %s）：%s；退出时可按 y 一键更新，或运行 shtech-connect update",
						info.LatestVersion, info.CurrentVersion, info.ReleaseURL))
			}
			updateCh <- updateResult{info: info, err: uerr}
		}()
	}

	promptUpdate := func(waitTimeout time.Duration, afterDaemonSpawn bool) bool {
		if updateCh == nil || *noPause || !term.IsTerminal(int(os.Stdin.Fd())) {
			return false
		}
		var ur updateResult
		got := false
		if waitTimeout > 0 {
			select {
			case ur = <-updateCh:
				got = true
			case <-time.After(waitTimeout):
			}
		} else {
			select {
			case ur = <-updateCh:
				got = true
			default:
			}
		}
		if !got || ur.err != nil || !ur.info.HasUpdate {
			return false
		}
		fmt.Printf("\n%s 发现新版本 %s（当前 %s）\n", th.LevelTag("INFO"), th.Accent(ur.info.LatestVersion), th.Dim(ur.info.CurrentVersion))
		fmt.Printf("  发布页：%s\n", th.URL(ur.info.ReleaseURL))
		fmt.Print(th.Key("是否立即从 GitHub 下载、校验 SHA256 并自动更新？[y/N]："))
		ans, _ := bufio.NewReader(os.Stdin).ReadString('\n')
		ans = strings.ToLower(strings.TrimSpace(ans))
		if ans != "y" && ans != "yes" {
			return true
		}
		exe, eErr := os.Executable()
		if eErr != nil {
			fmt.Fprintf(os.Stderr, "%s 无法获取当前程序路径：%v\n", eth.LevelTag("ERR"), eErr)
			return true
		}
		fmt.Println(th.Dim("正在下载并校验 SHA256..."))
		uctx, ucancel := context.WithTimeout(context.Background(), 60*time.Second)
		aErr := updater.NewClient().Apply(uctx, ur.info, exe)
		ucancel()
		if aErr != nil {
			logger.Error("updater", "update_apply_failed", aErr.Error())
			fmt.Fprintf(os.Stderr, "%s 自动更新失败：%s\n", eth.LevelTag("ERR"), eth.Err(aErr.Error()))
			fmt.Fprintf(os.Stderr, "  手动下载：%s\n", eth.URL(ur.info.ReleaseURL))
			return true
		}
		logger.Info("updater", "update_applied", fmt.Sprintf("updated %s -> %s", version, ur.info.LatestVersion))
		if afterDaemonSpawn {
			fmt.Printf("%s 已更新至 %s！下次先运行 %s，再运行 %s 生效。\n",
				th.LevelTag("OK"), th.OK(ur.info.LatestVersion), th.Cmd(cli+" stop"), th.Cmd(cli+" start"))
		} else {
			fmt.Printf("%s 已更新至 %s！重新启动 shtech-connect 即可使用新版本。\n", th.LevelTag("OK"), th.OK(ur.info.LatestVersion))
		}
		return true
	}

	eng := engine.New(cfg, logger, version)
	if !*foreground {
		// 1. If an instance is already running, always perform a live end-to-end diagnostic
		// (never trust cached HEALTHY state alone) and immediately trigger /recover if broken.
		if existing, rErr := runtime.ReadInfo(cfg.RuntimeFile()); rErr == nil {
			if live, qErr := runtime.QueryStatus(existing); qErr == nil {
				probeTarget := cfg.ProbeTarget
				httpBind, socksBind := live.HTTPBind, live.SocksBind
				if httpBind == "" {
					httpBind = cfg.HTTPBind
				}
				if socksBind == "" {
					socksBind = cfg.SocksBind
				}
				liveProbe := probe.ProbeBoth(httpBind, socksBind, probeTarget, 3*time.Second)
				sp, _ := sysproxy.Current()
				cs := clash.Inspect(filepath.Base(exePathHint))

				if isLiveHealthy(live, liveProbe) {
					fmt.Printf("%s shtech-connect 运行正常（PID=%s 状态=%s 版本=%s）\n",
						th.LevelTag("OK"), th.Bold(fmt.Sprint(live.PID)), th.StateText(live.State), th.Accent(live.Version))
					printLiveDiagnostic(th, live, liveProbe, sp, cs, logPath)
					if live.PACURL != "" && (live.ProxyMode == config.ProxyModeAuto || live.ProxyMode == config.ProxyModePAC) {
						fmt.Printf("  PAC 地址：%s\n", th.URL(live.PACURL))
					}
					fmt.Printf("  管理命令：再运行 %s 可复诊  |  %s\n", th.Cmd(cli), th.Cmd(cli+" stop"))
					_ = handleBrowserRoutingAndClash(th, eth, cfg, cli, live.ProxyMode, sp, cs, !*noPause && term.IsTerminal(int(os.Stdin.Fd())), logger)
					if hint := ui.CurrentPathHint(exePathHint, inPath); hint != "" {
						fmt.Printf("  %s\n", th.Dim(hint))
					}
					promptUpdate(0, true)
					if !*noPause && pauseCheck() {
						fmt.Fprint(os.Stderr, "\n按回车键关闭窗口...")
						_, _ = bufio.NewReader(os.Stdin).ReadString('\n')
					}
					return 0, logPath
				}

				tag := "WARN"
				if live.State == string(engine.StateFailed) || liveProbe.Code == probe.CodeNetworkDown || liveProbe.Code == probe.CodeAuthExpired {
					tag = "ERR"
				}
				fmt.Printf("%s 检测到后台隧道异常（PID=%s 后台状态=%s 实时探测=%s 版本=%s）\n",
					th.LevelTag(tag), th.Bold(fmt.Sprint(live.PID)), th.StateText(live.State), th.StateText(string(liveProbe.Code)), th.Accent(live.Version))
				printLiveDiagnostic(th, live, liveProbe, sp, cs, logPath)
				if live.LastError != "" {
					fmt.Printf("  最近异常：%s\n", eth.Err(live.LastError))
				}
				if recent, lErr := obs.ReadEvents(logPath, obs.Query{MinLevel: "warn", Tail: 3}); lErr == nil && len(recent) > 0 {
					fmt.Println(th.Key("  最近警告/错误："))
					for _, ev := range recent {
						fmt.Printf("    %s %s %s\n", th.Dim(ev.TS), th.LevelTag(ev.Level), ev.Msg)
					}
				}
				if recErr := runtime.RequestRecover(existing); recErr == nil {
					fmt.Println(th.Info("  正在触发立即重连与实时复诊（最多等待 12s）..."))
					recDeadline := time.Now().Add(12 * time.Second)
					for time.Now().Before(recDeadline) {
						time.Sleep(500 * time.Millisecond)
						if updated, uErr := runtime.QueryStatus(existing); uErr == nil {
							live = updated
						}
						liveProbe = probe.ProbeBoth(httpBind, socksBind, probeTarget, 2*time.Second)
						if isLiveHealthy(live, liveProbe) {
							break
						}
					}
					if isLiveHealthy(live, liveProbe) {
						fmt.Printf("%s 已恢复并实测连通（PID=%d，HTTP %dms / SOCKS5 %dms）\n",
							th.LevelTag("OK"), live.PID, liveProbe.HTTP.LatencyMS, liveProbe.SOCKS5.LatencyMS)
						promptUpdate(0, true)
						return 0, logPath
					}
				}
				fmt.Fprintf(os.Stderr, "\n%s 隧道仍未恢复（后台状态=%s 实时探测=%s）。\n", eth.LevelTag("ERR"), live.State, liveProbe.Code)
				if !liveProbe.HTTP.OK || !liveProbe.SOCKS5.OK {
					fmt.Fprintf(os.Stderr, "  实时错误：HTTP=%s | SOCKS5=%s\n", eth.Err(liveProbe.HTTP.Message), eth.Err(liveProbe.SOCKS5.Message))
				}
				if live.LastError != "" {
					fmt.Fprintf(os.Stderr, "  最新异常：%s\n", eth.Err(live.LastError))
				}
				fmt.Fprintf(os.Stderr, "  排查建议：确认本机网络可用后运行 %s 或 %s；如需彻底重启可先 %s。\n",
					th.Cmd(cli+" doctor"), th.Cmd(cli+" logs --level warn --tail 20"), th.Cmd(cli+" stop"))
				if !*noPause {
					waitExitIfStandalone(1, logPath)
				}
				return 1, logPath
			}
		}

		// 2. Foreground preflight & interactive auth (stays in window for login/captcha/errors).
		if err := eng.PreflightAuth(ctx); err != nil {
			redacted := obs.Redact(err.Error())
			fmt.Fprintf(os.Stderr, "\n%s %s\n", eth.LevelTag("ERR"), eth.Err("启动前认证失败："+redacted))
			fmt.Fprintf(os.Stderr, "%s\n", eth.Accent(formatStartErrorHintWithCmd(redacted, cli)))
			if hint := ui.CurrentPathHint(exePathHint, inPath); hint != "" {
				fmt.Fprintf(os.Stderr, "%s\n", eth.Dim(hint))
			}
			fmt.Fprintf(os.Stderr, "%s %s\n", eth.Key("可追溯日志："), eth.Path(logPath))
			promptUpdate(1500*time.Millisecond, false)
			if !*noPause {
				waitExitIfStandalone(1, logPath)
			}
			return 1, logPath
		}

		// 3. Spawn detached windowless daemon child (prefer installed copy if user just installed).
		exePath := exePathHint
		if exePath == "" {
			exePath, err = os.Executable()
			if err != nil {
				fmt.Fprintf(os.Stderr, "%s 获取当前程序路径失败：%v\n", eth.LevelTag("ERR"), err)
				if !*noPause {
					waitExitIfStandalone(1, logPath)
				}
				return 1, logPath
			}
		}
		childArgs := []string{"start", "--daemon-child", "--proxy", string(cfg.ProxyMode), "--no-pause", "--no-update-check"}
		if cfg.Debug {
			childArgs = append(childArgs, "--debug")
		}
		if *stateDir != "" {
			childArgs = append(childArgs, "--state-dir", cfg.StateDir)
		}
		childPID, err := daemon.SpawnDetached(exePath, childArgs, []string{"SHTECH_NO_PAUSE=1"})
		if err != nil {
			fmt.Fprintf(os.Stderr, "%s 拉起后台守护进程失败：%v\n", eth.LevelTag("ERR"), err)
			if !*noPause {
				waitExitIfStandalone(1, logPath)
			}
			return 1, logPath
		}
		fmt.Printf("%s 认证通过，正在拉起后台无窗服务（PID=%d），等待隧道就绪...\n", th.Info("[INFO]"), childPID)

		// 4. Wait until child reports HEALTHY (or fails fast).
		deadline := time.Now().Add(25 * time.Second)
		var readyInfo *runtime.Info
		var failReason string
		for time.Now().Before(deadline) {
			if info, rErr := runtime.ReadInfo(cfg.RuntimeFile()); rErr == nil && info.PID == childPID {
				if live, qErr := runtime.QueryStatus(info); qErr == nil {
					if live.State == string(engine.StateHealthy) {
						readyInfo = &live
						break
					}
					if live.State == string(engine.StateFailed) {
						failReason = live.LastError
						break
					}
				}
			}
			time.Sleep(250 * time.Millisecond)
		}
		if readyInfo == nil {
			if failReason == "" {
				failReason = "等待后台进程进入 HEALTHY 状态超时（25s）"
			}
			fmt.Fprintf(os.Stderr, "\n%s %s\n", eth.LevelTag("ERR"), eth.Err("后台启动失败："+failReason))
			if recent, lErr := obs.ReadEvents(logPath, obs.Query{MinLevel: "warn", Tail: 5}); lErr == nil && len(recent) > 0 {
				fmt.Fprintln(os.Stderr, eth.Key("最近警告/错误日志："))
				for _, ev := range recent {
					fmt.Fprintf(os.Stderr, "  %s %s %s\n", eth.Dim(ev.TS), eth.LevelTag(ev.Level), ev.Msg)
				}
			}
			fmt.Fprintf(os.Stderr, "%s %s\n", eth.Key("完整日志："), eth.Path(logPath))
			promptUpdate(1500*time.Millisecond, false)
			if !*noPause {
				waitExitIfStandalone(1, logPath)
			}
			return 1, logPath
		}

		fmt.Println(th.Rule())
		fmt.Printf("%s %s\n", th.LevelTag("OK"), th.OK(fmt.Sprintf("已转入后台无窗常驻运行（PID=%d，状态=%s）", readyInfo.PID, readyInfo.State)))
		fmt.Printf("  本地代理：%s | %s（策略：%s）\n", th.URL("http://"+readyInfo.HTTPBind), th.URL("socks5://"+readyInfo.SocksBind), th.Bold(string(readyInfo.ProxyMode)))
		if readyInfo.PACURL != "" && (readyInfo.ProxyMode == config.ProxyModeAuto || readyInfo.ProxyMode == config.ProxyModePAC) {
			fmt.Printf("  智能分流：%s%s\n", th.URL(readyInfo.PACURL), th.Dim("（仅校园网 IP、上科大域名与科研期刊走代理，其余 DIRECT）"))
		} else if readyInfo.ProxyMode == config.ProxyModeGlobal {
			fmt.Printf("  代理模式：%s\n", th.Warn("已显式启用全局系统 HTTP 代理"))
		}
		if readyInfo.VirtualIP != "" {
			fmt.Printf("  虚拟 IP ：%s\n", th.Info(readyInfo.VirtualIP))
		}
		if readyInfo.Nodes != nil && len(readyInfo.Nodes.BestNodes) > 0 {
			var pairs []string
			for _, n := range readyInfo.Nodes.BestNodes {
				pairs = append(pairs, n)
			}
			fmt.Printf("  网关节点：%s\n", th.URL(strings.Join(pairs, ", ")))
		}
		fmt.Printf("  常用命令：再运行 %s 实时诊断  |  %s  |  %s  |  %s\n",
			th.Cmd(cli), th.Cmd(cli+" doctor"),
			th.Cmd(cli+" logs --level warn"), th.Cmd(cli+" stop"))
		spNow, _ := sysproxy.Current()
		csNow := clash.Inspect(filepath.Base(exePath))
		needPause := handleBrowserRoutingAndClash(th, eth, cfg, cli, readyInfo.ProxyMode, spNow, csNow, !*noPause && term.IsTerminal(int(os.Stdin.Fd())), logger)
		if hint := ui.CurrentPathHint(exePathHint, inPath); hint != "" {
			fmt.Printf("  %s\n", th.Dim(hint))
		}
		fmt.Printf("  日志文件：%s\n", th.Path(logPath))
		fmt.Println(th.Dim("  现在可以安全关闭本窗口，VPN 将继续在后台运行。"))
		fmt.Println(th.Rule())
		promptUpdate(0, true)
		if needPause && !*noPause && pauseCheck() {
			fmt.Fprint(os.Stderr, "\n按回车键关闭窗口...")
			_, _ = bufio.NewReader(os.Stdin).ReadString('\n')
		}
		return 0, logPath
	}

	// Explicit --foreground mode runs in the current console.
	installConsoleCloseHandler(func() {
		stop()
		_, _ = proxyguard.RestoreTargetIfOrphaned(cfg.PrevProxyFile(), cfg.HTTPBind, "http://"+cfg.PACBind+"/proxy.pac", 0, sysproxy.Current, sysproxy.Restore, sysproxy.DisableTargetIfMatches)
	})
	runErr := eng.Run(ctx)
	exitCode := 0
	if runErr != nil {
		exitCode = 1
		redacted := obs.Redact(runErr.Error())
		fmt.Fprintf(os.Stderr, "\n%s %s\n", eth.LevelTag("ERR"), eth.Err("启动失败："+redacted))
		fmt.Fprintf(os.Stderr, "%s\n", eth.Accent(formatStartErrorHintWithCmd(redacted, cli)))
		if hint := ui.CurrentPathHint(exePathHint, inPath); hint != "" {
			fmt.Fprintf(os.Stderr, "%s\n", eth.Dim(hint))
		}
		fmt.Fprintf(os.Stderr, "%s %s\n", eth.Key("可追溯日志："), eth.Path(logPath))
	}

	waitTimeout := time.Duration(0)
	if exitCode != 0 {
		waitTimeout = 1500 * time.Millisecond
	}
	promptedUpdate := promptUpdate(waitTimeout, false)
	if !*noPause {
		if exitCode != 0 {
			waitExitIfStandalone(exitCode, logPath)
		} else if promptedUpdate && pauseCheck() {
			fmt.Fprint(os.Stderr, "\n按回车键关闭窗口...")
			_, _ = bufio.NewReader(os.Stdin).ReadString('\n')
		}
	}
	return exitCode, logPath
}

func cmdStatus(args []string) int {
	fs := flag.NewFlagSet("status", flag.ContinueOnError)
	asJSON := fs.Bool("json", false, "以 JSON 格式输出")
	stateDir := fs.String("state-dir", "", "覆盖状态目录路径")
	if err := fs.Parse(args); err != nil {
		return 2
	}
	cfg, err := config.Load(*stateDir)
	if err != nil {
		fmt.Fprintf(os.Stderr, "[ERR] 读取配置失败：%v\n", err)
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

	th := ui.Stdout()
	okText := "异常"
	if res.OK {
		okText = "正常"
	}
	fmt.Print(th.Banner(version, "隧道与运行状态"))
	fmt.Printf("隧道总览      ：%s（%s）\n", th.StateText(string(res.Code)), th.StateText(okText))
	fmt.Printf("  HTTP   %s %s%s\n", th.URL(fmt.Sprintf("%-16s", cfg.HTTPBind)), th.StateText(string(res.HTTP.Code)), th.Dim(fmt.Sprintf("（%dms）", res.HTTP.LatencyMS)))
	fmt.Printf("  SOCKS5 %s %s%s\n", th.URL(fmt.Sprintf("%-16s", cfg.SocksBind)), th.StateText(string(res.SOCKS5.Code)), th.Dim(fmt.Sprintf("（%dms）", res.SOCKS5.LatencyMS)))
	if liveInfo != nil {
		fmt.Printf("运行实例      ：PID=%s 状态=%s 版本=%s\n", th.Bold(fmt.Sprint(liveInfo.PID)), th.StateText(liveInfo.State), th.Accent(liveInfo.Version))
		fmt.Printf("  程序路径    ：%s\n", th.Path(liveInfo.Executable))
		fmt.Printf("  代理模式    ：%s | 虚拟 IP：%s\n", th.Bold(string(liveInfo.ProxyMode)), th.Info(liveInfo.VirtualIP))
		if liveInfo.Nodes != nil {
			major := liveInfo.Nodes.BestNodes[liveInfo.Nodes.MajorGroup]
			if major != "" {
				fmt.Printf("  主节点      ：%s%s\n", th.URL(major), th.Dim("（探测时间="+liveInfo.Nodes.LastProbeAt.Format("15:04:05")+"）"))
			} else if len(liveInfo.Nodes.BestNodes) > 0 {
				var pairs []string
				for g, n := range liveInfo.Nodes.BestNodes {
					pairs = append(pairs, g+"="+n)
				}
				fmt.Printf("  当前节点    ：%s%s\n", th.URL(strings.Join(pairs, ", ")), th.Dim("（探测时间="+liveInfo.Nodes.LastProbeAt.Format("15:04:05")+"）"))
			} else {
				fmt.Printf("  当前节点    ：%s%s\n", th.Warn("无"), th.Dim("（探测时间="+liveInfo.Nodes.LastProbeAt.Format("15:04:05")+"）"))
			}
			for g, kept := range liveInfo.Nodes.Retained {
				if kept {
					fmt.Printf("  %s %s\n", th.LevelTag("WARN"), th.Warn(fmt.Sprintf("节点组 %s 探测失败，正在保留上次可用节点", g)))
				}
			}
		}
		if liveInfo.LastError != "" {
			fmt.Printf("  最近异常    ：%s%s\n", th.Err(liveInfo.LastError), th.Dim("（"+liveInfo.LastErrorAt.Format(time.RFC3339)+"）"))
		}
	} else {
		fmt.Printf("运行实例      ：%s\n", th.Dim("未运行（未找到有效 runtime.json）"))
	}
	proxyEnabled := "否"
	if sp.Enabled {
		proxyEnabled = "是"
	}
	if sp.AutoConfigURL != "" && !sp.Enabled {
		fmt.Printf("系统代理      ：%s PAC=%s\n", th.OK("智能分流"), th.URL(sp.AutoConfigURL))
	} else {
		fmt.Printf("系统代理      ：全局启用=%s 地址=%s\n", th.Bold(proxyEnabled), th.URL(fmt.Sprintf("%q", sp.Server)))
		if liveInfo != nil && liveInfo.PACURL != "" {
			fmt.Printf("  PAC 地址    ：%s\n", th.URL(liveInfo.PACURL))
		}
	}
	clashLine := cs.Summary
	if cs.Running && (!cs.HasProcessDir || !cs.HasAuthCIDR || !cs.HasVPNRule || !cs.HasIDSRule) {
		clashLine = th.Warn(cs.Summary)
	}
	fmt.Printf("Clash 状态    ：%s\n", clashLine)
	fmt.Printf("日志路径      ：%s\n", th.Path(cfg.EventsLogFile()))
	if res.OK {
		return 0
	}
	return 1
}

func cmdStop(args []string) int {
	fs := flag.NewFlagSet("stop", flag.ContinueOnError)
	stateDir := fs.String("state-dir", "", "覆盖状态目录路径")
	if err := fs.Parse(args); err != nil {
		return 2
	}
	cfg, err := config.Load(*stateDir)
	if err != nil {
		fmt.Fprintf(os.Stderr, "[ERR] 读取配置失败：%v\n", err)
		return 1
	}
	defaultPACURL := "http://" + cfg.PACBind + "/proxy.pac"
	info, err := runtime.ReadInfo(cfg.RuntimeFile())
	if err != nil {
		action, rerr := proxyguard.RestoreTargetIfOrphaned(cfg.PrevProxyFile(), cfg.HTTPBind, defaultPACURL, 0, sysproxy.Current, sysproxy.Restore, sysproxy.DisableTargetIfMatches)
		if action == "restored_from_backup" {
			fmt.Println("已恢复先前的系统代理设置。")
		} else if action == "disabled_stuck_proxy" {
			fmt.Printf("已清除残留的系统代理/PAC 设置（%s），网页访问已恢复。\n", cfg.HTTPBind)
		} else if rerr != nil {
			fmt.Fprintf(os.Stderr, "[WARN] 清理残留系统代理失败：%v\n", rerr)
		}
		fmt.Println("未发现正在运行的 shtech-connect 实例。")
		return 0
	}
	pacTarget := info.PACURL
	if pacTarget == "" {
		pacTarget = defaultPACURL
	}
	if err := runtime.RequestShutdown(info); err != nil {
		fmt.Fprintf(os.Stderr, "[WARN] 停止请求失败（%v），可能残留过期的 runtime.json\n", err)
		action, rerr := proxyguard.RestoreTargetIfOrphaned(cfg.PrevProxyFile(), cfg.HTTPBind, pacTarget, 0, sysproxy.Current, sysproxy.Restore, sysproxy.DisableTargetIfMatches)
		if action == "restored_from_backup" {
			fmt.Println("已恢复先前的系统代理设置。")
		} else if action == "disabled_stuck_proxy" {
			fmt.Printf("已清除残留的系统代理/PAC 设置（%s），网页访问已恢复。\n", cfg.HTTPBind)
		} else if rerr != nil {
			fmt.Fprintf(os.Stderr, "[WARN] 清理残留系统代理失败：%v\n", rerr)
		}
		return 1
	}
	fmt.Printf("已向 PID %d 发送优雅停止请求。\n", info.PID)
	return 0
}

func cmdDoctor(args []string) int {
	fs := flag.NewFlagSet("doctor", flag.ContinueOnError)
	stateDir := fs.String("state-dir", "", "覆盖状态目录路径")
	if err := fs.Parse(args); err != nil {
		return 2
	}
	cfg, err := config.Load(*stateDir)
	if err != nil {
		fmt.Fprintf(os.Stderr, "[FAIL] 配置：%v\n", err)
		return 1
	}
	th := ui.Stdout()
	cli, _, _ := currentCLI()
	fmt.Print(th.Banner(version, "环境与连通性体检"))
	passes, warnings, failures := 0, 0, 0
	report := func(status, name, detail string) {
		fmt.Printf("%s %s %s\n", th.LevelTag(status), th.Key(fmt.Sprintf("%-14s", name)), detail)
		switch status {
		case "PASS":
			passes++
		case "WARN":
			warnings++
		case "FAIL":
			failures++
		}
	}

	report("PASS", "状态目录", cfg.StateDir)
	if c, err := cred.Load(cfg.StateDir); err == nil {
		report("PASS", "登录凭据", "已配置（来源："+c.Source+"）")
	} else {
		report("WARN", "登录凭据", fmt.Sprintf("尚未保存（请运行 %s login）", cli))
	}

	checkTCP := func(name, addr string) {
		start := time.Now()
		conn, err := net.DialTimeout("tcp", addr, 4*time.Second)
		if err != nil {
			report("FAIL", name, fmt.Sprintf("%s 不可达：%v", addr, err))
			return
		}
		_ = conn.Close()
		report("PASS", name, fmt.Sprintf("%s 可达（%dms）", addr, time.Since(start).Milliseconds()))
	}
	checkTCP("VPN 网关 IP", net.JoinHostPort(cfg.GatewayFallbackIP, "443"))
	checkTCP("回退公网 DNS", net.JoinHostPort(cfg.SecondaryDNS, "53"))

	client := &http.Client{Timeout: 4 * time.Second, Transport: &http.Transport{Proxy: nil}}
	if resp, err := client.Get(cas.BaseURL + "/authserver/login"); err != nil {
		report("WARN", "CAS 登录页", fmt.Sprintf("直连探测失败：%v", err))
	} else {
		_ = resp.Body.Close()
		report("PASS", "CAS 登录页", fmt.Sprintf("HTTP %d", resp.StatusCode))
	}

	exe, _ := os.Executable()
	cs := clash.Inspect(filepath.Base(exe))
	if cs.Running && !cs.SplitRulesOK() {
		report("WARN", "Clash 规则", fmt.Sprintf("%s（直接运行 %s 即可自动备份并补齐 Script.js）", cs.Summary, cli))
	} else {
		report("PASS", "Clash 规则", cs.Summary)
	}

	if sp, err := sysproxy.Current(); err == nil {
		enabled := "否"
		if sp.Enabled {
			enabled = "是"
		}
		defaultPACURL := "http://" + cfg.PACBind + "/proxy.pac"
		_, rtErr := runtime.ReadInfo(cfg.RuntimeFile())
		if rtErr != nil && ((sp.Enabled && sp.Server == cfg.HTTPBind) || sp.AutoConfigURL == defaultPACURL) {
			report("FAIL", "系统代理", fmt.Sprintf("检测到残留系统代理/PAC（server=%q pac=%q）但无运行实例（修复：运行 %s stop 立即恢复网络）", sp.Server, sp.AutoConfigURL, cli))
		} else if sp.AutoConfigURL != "" && !sp.Enabled {
			report("PASS", "系统代理", fmt.Sprintf("智能分流 PAC=%s", sp.AutoConfigURL))
		} else {
			report("PASS", "系统代理", fmt.Sprintf("全局启用=%s 地址=%q", enabled, sp.Server))
		}
	}
	res := probe.ProbeBoth(cfg.HTTPBind, cfg.SocksBind, cfg.ProbeTarget, 4*time.Second)
	if res.OK {
		report("PASS", "隧道探测", fmt.Sprintf("HTTP %dms / SOCKS5 %dms", res.HTTP.LatencyMS, res.SOCKS5.LatencyMS))
	} else {
		report("WARN", "隧道探测", fmt.Sprintf("%s（HTTP=%s，SOCKS5=%s）", res.Code, res.HTTP.Message, res.SOCKS5.Message))
	}
	if _, err := os.Stat(cfg.EventsLogFile()); err == nil {
		report("PASS", "日志文件", th.Path(cfg.EventsLogFile()))
	} else {
		report("WARN", "日志文件", "暂无日志（"+th.Path(cfg.EventsLogFile())+"）")
	}
	fmt.Println(th.Rule())
	fmt.Printf("体检汇总：%s  %s  %s\n",
		th.OK(fmt.Sprintf("%d 通过", passes)),
		th.Warn(fmt.Sprintf("%d 警告", warnings)),
		th.Err(fmt.Sprintf("%d 失败", failures)))
	if failures > 0 {
		return 1
	}
	return 0
}

func cmdLogs(args []string) int {
	fs := flag.NewFlagSet("logs", flag.ContinueOnError)
	level := fs.String("level", "", "最低日志级别（dbg / info / warn / err）")
	component := fs.String("component", "", "按组件过滤（cas/dns/node/probe/proxy/clash/engine/socks5/http/keepalive）")
	sinceStr := fs.String("since", "", "时间窗口（例如 30m、2h）")
	tail := fs.Int("tail", 50, "仅显示最近 N 条")
	asJSON := fs.Bool("json", false, "输出原始 JSON Lines")
	printPath := fs.Bool("path", false, "仅打印 events.jsonl 文件路径并退出")
	stateDir := fs.String("state-dir", "", "覆盖状态目录路径")
	if err := fs.Parse(args); err != nil {
		return 2
	}
	cfg, err := config.Load(*stateDir)
	if err != nil {
		fmt.Fprintf(os.Stderr, "[ERR] 读取配置失败：%v\n", err)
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
			fmt.Fprintf(os.Stderr, "[ERR] --since 参数无效 %q：%v\n", *sinceStr, err)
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
		fmt.Fprintf(os.Stderr, "[ERR] 读取日志失败：%v\n", err)
		return 1
	}
	th := ui.Stdout()
	for _, ev := range events {
		if *asJSON {
			b, _ := json.Marshal(ev)
			fmt.Println(string(b))
			continue
		}
		extra := ""
		if ev.Err != "" {
			extra += " " + th.Err(fmt.Sprintf("错误=%q", ev.Err))
		}
		if ev.DurationMS != nil {
			extra += th.Dim(fmt.Sprintf(" 耗时=%dms", *ev.DurationMS))
		}
		if ev.TraceID != "" {
			extra += th.Dim(fmt.Sprintf(" trace=%s", ev.TraceID))
		}
		msg := ev.Msg
		if ev.Level == "ERR" {
			msg = th.Err(ev.Msg)
		} else if ev.Level == "WARN" {
			msg = th.Warn(ev.Msg)
		}
		fmt.Printf("%s %s %s %s%s\n", th.Dim(ev.TS), th.LevelTag(ev.Level), th.Component(ev.Component), msg, extra)
	}
	return 0
}

func cmdLogin(args []string) int {
	fs := flag.NewFlagSet("login", flag.ContinueOnError)
	stateDir := fs.String("state-dir", "", "覆盖状态目录路径")
	if err := fs.Parse(args); err != nil {
		return 2
	}
	cfg, err := config.Load(*stateDir)
	if err != nil {
		fmt.Fprintf(os.Stderr, "[ERR] 读取配置失败：%v\n", err)
		return 1
	}
	reader := bufio.NewReader(os.Stdin)
	fmt.Print("上科大学号：")
	username, err := reader.ReadString('\n')
	if err != nil {
		return 1
	}
	username = strings.TrimSpace(username)
	fmt.Print("上科大密码（输入不回显）：")
	pwBytes, err := term.ReadPassword(int(os.Stdin.Fd()))
	fmt.Println()
	if err != nil {
		fmt.Fprintf(os.Stderr, "[ERR] 读取密码失败：%v\n", err)
		return 1
	}
	location, err := cred.Save(cfg.StateDir, username, string(pwBytes))
	if err != nil {
		fmt.Fprintf(os.Stderr, "[ERR] 保存凭据失败：%v\n", err)
		return 1
	}
	cli, _, _ := currentCLI()
	fmt.Printf("%s 凭据已安全保存至：%s\n", ui.Stdout().LevelTag("OK"), ui.Stdout().Path(location))
	fmt.Printf("下一步：运行 %s 启动连接。\n", ui.Stdout().Cmd(cli+" start --proxy auto"))
	return 0
}

func cmdLogout(args []string) int {
	fs := flag.NewFlagSet("logout", flag.ContinueOnError)
	stateDir := fs.String("state-dir", "", "覆盖状态目录路径")
	if err := fs.Parse(args); err != nil {
		return 2
	}
	cfg, err := config.Load(*stateDir)
	if err != nil {
		fmt.Fprintf(os.Stderr, "[ERR] 读取配置失败：%v\n", err)
		return 1
	}
	removed, err := cred.Delete(cfg.StateDir)
	if err != nil {
		fmt.Fprintf(os.Stderr, "[ERR] 清除凭据失败：%v\n", err)
		return 1
	}
	if removed {
		fmt.Println("已清除保存的登录凭据。")
	} else {
		fmt.Println("未发现保存的登录凭据。")
	}
	return 0
}

func cmdTrust(args []string) int {
	action := "status"
	if len(args) > 0 && !strings.HasPrefix(args[0], "-") {
		action = args[0]
		args = args[1:]
	}
	fs := flag.NewFlagSet("trust", flag.ContinueOnError)
	stateDir := fs.String("state-dir", "", "覆盖状态目录路径")
	if err := fs.Parse(args); err != nil {
		return 2
	}
	cfg, err := config.Load(*stateDir)
	if err != nil {
		fmt.Fprintf(os.Stderr, "[ERR] 读取配置失败：%v\n", err)
		return 1
	}
	authData, err := os.ReadFile(cfg.ClientDataFile())
	if err != nil {
		fmt.Fprintf(os.Stderr, "[ERR] 未找到会话缓存（%s）；请先启动一次 shtech-connect 完成登录。\n", cfg.ClientDataFile())
		return 1
	}
	dnsSrv, err := dnsfallback.Start(cfg.ServerAddress, cfg.GatewayFallbackIP, func(string, string) {})
	if err != nil {
		fmt.Fprintf(os.Stderr, "[ERR] 启动网关 DNS 解析失败：%v\n", err)
		return 1
	}
	defer dnsSrv.Close()

	switch action {
	case "status":
		res, err := atrustclient.QueryTrustedDevices(cfg.ServerAddress, cfg.ServerPort, authData, "", true, dnsSrv.Addr(), "")
		if err != nil {
			fmt.Fprintf(os.Stderr, "[ERR] 查询授信设备状态失败：%v\n", obs.Redact(err.Error()))
			return 1
		}
		th := ui.Stdout()
		trustedText := th.Warn("否")
		if res.IsTrusted() {
			trustedText = th.OK("是")
		}
		selfBindText := th.Warn("否")
		if res.TrustDeviceConfig.Enable && res.TrustDeviceConfig.EnableSelfBind == 1 {
			selfBindText = th.OK("是")
		}
		fmt.Print(th.Banner(version, "授信设备状态"))
		fmt.Printf("本机已授信    ：%s\n", trustedText)
		fmt.Printf("允许自助绑定  ：%s\n", selfBindText)
		fmt.Printf("授信设备数    ：%s / %d%s\n",
			th.Bold(fmt.Sprint(res.CurrentTrustDeviceCount)), res.MaxDeviceCount,
			th.Dim(fmt.Sprintf("（PC 上限 %d，移动端上限 %d）", res.TrustDeviceConfig.PCLimit, res.TrustDeviceConfig.MobileLimit)))
		for i, d := range res.Devices {
			mark := ""
			if res.SelfID != "" && d.ID == res.SelfID {
				mark = " " + th.OK("[本机]")
			}
			online := th.Dim("离线")
			if d.OnlineStatus {
				online = th.OK("在线")
			}
			fmt.Printf("  %s %s | %s %s | %s%s\n", th.Accent(fmt.Sprintf("[%d]", i+1)), th.Key(d.DeviceType), d.OS, d.OSVersion, online, mark)
		}
		return 0
	case "bind":
		if err := atrustclient.SetTrusted(cfg.ServerAddress, cfg.ServerPort, authData, true, "", true, dnsSrv.Addr(), ""); err != nil {
			fmt.Fprintf(os.Stderr, "[ERR] 绑定授信设备失败：%v\n", obs.Redact(err.Error()))
			if strings.Contains(err.Error(), "73700001") {
				fmt.Fprintln(os.Stderr, "说明：当前复用会话尚未通过增强认证（短信验证码）。在下次重新登录完成短信验证后，auto_trust 会自动尝试绑定本机。")
			}
			return 1
		}
		fmt.Println("已完成当前设备的授信绑定（后续重登可减少短信验证）。")
		return 0
	case "unbind":
		if err := atrustclient.SetTrusted(cfg.ServerAddress, cfg.ServerPort, authData, false, "", true, dnsSrv.Addr(), ""); err != nil {
			fmt.Fprintf(os.Stderr, "[ERR] 解绑授信设备失败：%v\n", obs.Redact(err.Error()))
			return 1
		}
		fmt.Println("已解除当前设备的授信绑定。")
		return 0
	default:
		fmt.Fprintf(os.Stderr, "未知 trust 操作 %q（可选：status / bind / unbind）\n", action)
		return 2
	}
}

func cmdAutostart(args []string) int {
	if len(args) == 0 {
		fmt.Fprintln(os.Stderr, "用法：shtech-connect autostart on|off|status [--proxy auto|pac|global|off]")
		return 2
	}
	action := args[0]
	fs := flag.NewFlagSet("autostart", flag.ContinueOnError)
	proxyFlag := fs.String("proxy", "auto", "开机自启的代理策略：auto（默认 PAC）/ pac / global / off")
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
			fmt.Fprintf(os.Stderr, "[ERR] 获取可执行文件路径失败：%v\n", err)
			return 1
		}
		st, err := autostart.Enable(exe, pm)
		if err != nil {
			fmt.Fprintf(os.Stderr, "[ERR] 开启开机自启失败：%v\n", err)
			return 1
		}
		fmt.Printf("已开启开机自启：%s（%s）\n", st.Target, st.Command)
		return 0
	case "off":
		removed, err := autostart.Disable()
		if err != nil {
			fmt.Fprintf(os.Stderr, "[ERR] 关闭开机自启失败：%v\n", err)
			return 1
		}
		if removed {
			fmt.Println("已关闭开机自启。")
		} else {
			fmt.Println("当前未开启开机自启。")
		}
		return 0
	case "status":
		st, err := autostart.GetStatus()
		if err != nil {
			fmt.Fprintf(os.Stderr, "[ERR] 查询开机自启状态失败：%v\n", err)
			return 1
		}
		enabled := "否"
		if st.Enabled {
			enabled = "是"
		}
		fmt.Printf("开机自启：已启用=%s 目标=%s 命令=%s\n", enabled, st.Target, st.Command)
		return 0
	default:
		fmt.Fprintf(os.Stderr, "未知 autostart 操作 %q（可选：on / off / status）\n", action)
		return 2
	}
}

func cmdExportClashRules(args []string) int {
	fs := flag.NewFlagSet("export-clash-rules", flag.ContinueOnError)
	output := fs.String("output", "", "输出 YAML 文件路径（省略则打印到标准输出）")
	includeAcademic := fs.Bool("include-academic", false, "同时包含内置科研期刊与学术数据库域名")
	stateDir := fs.String("state-dir", "", "覆盖状态目录路径")
	if err := fs.Parse(args); err != nil {
		return 2
	}
	cfg, err := config.Load(*stateDir)
	if err != nil {
		fmt.Fprintf(os.Stderr, "[ERR] 读取配置失败：%v\n", err)
		return 1
	}
	raw, err := os.ReadFile(engine.DomainsCacheFile(cfg.StateDir))
	if err != nil && !*includeAcademic {
		fmt.Fprintf(os.Stderr, "[ERR] 尚无缓存的域名列表（%s）；请先启动一次 shtech-connect。\n", engine.DomainsCacheFile(cfg.StateDir))
		return 1
	}
	var domains []string
	if err == nil {
		if err := json.Unmarshal(raw, &domains); err != nil {
			fmt.Fprintf(os.Stderr, "[ERR] 解析域名缓存失败：%v\n", err)
			return 1
		}
	}
	if *includeAcademic {
		domains = append(domains, pac.DefaultCampusDomains...)
		domains = append(domains, pac.DefaultAcademicDomains...)
		domains = append(domains, cfg.CustomProxyDomains...)
	}
	yamlOut := clash.ExportRuleProvider(domains)
	if *output == "" {
		fmt.Print(yamlOut)
		return 0
	}
	if err := os.WriteFile(*output, []byte(yamlOut), 0o644); err != nil {
		fmt.Fprintf(os.Stderr, "[ERR] 写入 %s 失败：%v\n", *output, err)
		return 1
	}
	fmt.Printf("已导出域名规则至 %s\n", *output)
	return 0
}

func cmdPAC(args []string) int {
	fs := flag.NewFlagSet("pac", flag.ContinueOnError)
	printScript := fs.Bool("print", false, "打印完整的 proxy.pac 脚本内容")
	output := fs.String("output", "", "将 proxy.pac 写入指定文件")
	asJSON := fs.Bool("json", false, "以 JSON 输出分流规则明细")
	stateDir := fs.String("state-dir", "", "覆盖状态目录路径")
	if err := fs.Parse(args); err != nil {
		return 2
	}
	cfg, err := config.Load(*stateDir)
	if err != nil {
		fmt.Fprintf(os.Stderr, "[ERR] 读取配置失败：%v\n", err)
		return 1
	}

	var rs pac.RuleSet
	pacURL := "http://" + cfg.PACBind + "/proxy.pac"
	live := false
	if info, rErr := runtime.ReadInfo(cfg.RuntimeFile()); rErr == nil && info.PACURL != "" {
		if resp, hErr := (&http.Client{Timeout: 2 * time.Second}).Get(strings.TrimSuffix(info.PACURL, "/proxy.pac") + "/pac/rules.json"); hErr == nil {
			defer resp.Body.Close()
			if resp.StatusCode == http.StatusOK && json.NewDecoder(resp.Body).Decode(&rs) == nil {
				pacURL = info.PACURL
				live = true
			}
		}
	}
	if !live {
		rs = pac.BuildRuleSet(pac.RuleOptions{
			ProxyAddr:                     cfg.HTTPBind,
			ServerDomains:                 engine.LoadCachedStrings(engine.DomainsCacheFile(cfg.StateDir)),
			ServerCIDRs:                   engine.LoadCachedStrings(cfg.IPResourcesCacheFile()),
			CustomProxyDomains:            cfg.CustomProxyDomains,
			CustomDirectDomains:           cfg.CustomDirectDomains,
			DisableBuiltinAcademicDomains: cfg.DisableBuiltinAcademicDomains,
			BlockedGatewayIPs:             []string{cfg.GatewayFallbackIP},
		})
	}

	if *output != "" {
		if err := os.WriteFile(*output, []byte(pac.RenderPAC(rs)), 0o644); err != nil {
			fmt.Fprintf(os.Stderr, "[ERR] 写入 %s 失败：%v\n", *output, err)
			return 1
		}
		fmt.Printf("已导出 proxy.pac 至 %s\n", *output)
		return 0
	}
	if *printScript {
		fmt.Print(pac.RenderPAC(rs))
		return 0
	}
	if *asJSON {
		enc := json.NewEncoder(os.Stdout)
		enc.SetIndent("", "  ")
		_ = enc.Encode(rs)
		return 0
	}

	th := ui.Stdout()
	fmt.Print(th.Banner(version, "智能分流 PAC 规则汇总"))
	source := "离线预览（基于本地缓存与内置规则）"
	if live {
		source = "运行中实时规则"
	}
	fmt.Printf("规则来源      ：%s\n", th.Bold(source))
	fmt.Printf("PAC 地址      ：%s\n", th.URL(pacURL))
	fmt.Printf("命中代理目标  ：%s（未命中全部 DIRECT，无 DNS 阻塞）\n", th.URL("PROXY "+rs.ProxyAddr+"; DIRECT"))
	fmt.Printf("域名规则      ：%s 条（校园=%d 服务端具体=%d 已过滤泛顶级域=%d 科研期刊=%d 自定义=%d）\n",
		th.Accent(fmt.Sprint(rs.Stats.TotalDomains)),
		rs.Stats.CampusDomains, rs.Stats.ServerDomains, rs.Stats.FilteredTLDs,
		rs.Stats.AcademicDomains, rs.Stats.CustomDomains)
	fmt.Printf("直连例外域名  ：%s 条（%s）\n", th.Bold(fmt.Sprint(rs.Stats.DirectDomains)), strings.Join(rs.DirectDomains, ", "))
	fmt.Printf("校园/资源网段 ：%s 条 CIDR（已排除网关回环 IP %d 个）\n", th.Accent(fmt.Sprint(rs.Stats.ProxyCIDRs)), rs.Stats.DirectIPs)
	fmt.Printf("自定义提示    ：可在 %s 中配置 custom_proxy_domains / custom_direct_domains / disable_builtin_academic_domains\n", th.Path(cfg.ConfigFile()))
	return 0
}

func maybePromptInstall(cfg config.Config, cli, exePath string, inPath, noPause bool) string {
	if noPause || !term.IsTerminal(int(os.Stdin.Fd())) {
		return ""
	}
	if !installer.ShouldOfferPrompt(cfg.StateDir, inPath, exePath) {
		return ""
	}
	installDir, err := installer.DefaultInstallDir()
	if err != nil {
		return ""
	}
	th := ui.Stdout()
	eth := ui.Stderr()
	fmt.Printf("\n%s 检测到 %s 尚未加入 PATH（当前位于 %s）。\n",
		th.LevelTag("INFO"), th.Bold("shtech-connect"), th.Path(exePath))
	fmt.Printf("是否安装至 %s 并加入当前用户 PATH？（免管理员，选 N 将不再提示）[y/N]：", th.Path(installDir))
	ans, rErr := bufio.NewReader(os.Stdin).ReadString('\n')
	if rErr != nil {
		return ""
	}
	ans = strings.ToLower(strings.TrimSpace(ans))
	if ans != "y" && ans != "yes" {
		_ = installer.MarkDeclined(cfg.StateDir)
		fmt.Println(th.Dim(fmt.Sprintf("已跳过并记住选择；日后如需安装可随时运行 %s install。", cli)))
		return ""
	}
	res, iErr := installer.Install(exePath)
	if iErr != nil {
		fmt.Fprintf(os.Stderr, "%s 自动安装失败（不影响本次连接）：%s\n", eth.LevelTag("WARN"), eth.Err(iErr.Error()))
		return ""
	}
	_ = installer.MarkInstalled(cfg.StateDir, res.Executable)
	fmt.Printf("%s 已安装至 %s\n", th.LevelTag("OK"), th.Path(res.Executable))
	if res.Note != "" {
		fmt.Printf("  %s\n", th.Accent(res.Note))
	}
	fmt.Println()
	return res.Executable
}

func cmdInstall(args []string) int {
	fs := flag.NewFlagSet("install", flag.ContinueOnError)
	if err := fs.Parse(args); err != nil {
		return 2
	}
	th := ui.Stdout()
	eth := ui.Stderr()
	exePath, err := os.Executable()
	if err != nil {
		fmt.Fprintf(os.Stderr, "%s 获取当前程序路径失败：%v\n", eth.LevelTag("ERR"), err)
		return 1
	}
	res, err := installer.Install(exePath)
	if err != nil {
		fmt.Fprintf(os.Stderr, "%s 安装失败：%s\n", eth.LevelTag("ERR"), eth.Err(err.Error()))
		return 1
	}
	if cfg, cErr := config.Load(""); cErr == nil {
		_ = installer.MarkInstalled(cfg.StateDir, res.Executable)
	}
	fmt.Print(th.Banner(version, "安装至当前用户目录"))
	if res.AlreadyInstalled {
		fmt.Printf("%s 可执行文件已位于：%s\n", th.LevelTag("OK"), th.Path(res.Executable))
	} else {
		fmt.Printf("%s 已安装至：%s\n", th.LevelTag("OK"), th.Path(res.Executable))
	}
	if res.Note != "" {
		fmt.Printf("PATH 状态     ：%s\n", th.Accent(res.Note))
	}
	return 0
}

func cmdUninstall(args []string) int {
	fs := flag.NewFlagSet("uninstall", flag.ContinueOnError)
	if err := fs.Parse(args); err != nil {
		return 2
	}
	th := ui.Stdout()
	eth := ui.Stderr()
	res, err := installer.Uninstall()
	if err != nil {
		fmt.Fprintf(os.Stderr, "%s 卸载失败：%s\n", eth.LevelTag("ERR"), eth.Err(err.Error()))
		return 1
	}
	fmt.Printf("%s 已清理安装文件与用户 PATH（目标：%s）\n", th.LevelTag("OK"), th.Path(res.Executable))
	if res.Note != "" {
		fmt.Printf("PATH 状态     ：%s\n", th.Accent(res.Note))
	}
	return 0
}

func cmdUpdate(args []string) int {
	fs := flag.NewFlagSet("update", flag.ContinueOnError)
	checkOnly := fs.Bool("check", false, "仅检查是否有新版本，不下载替换")
	yes := fs.Bool("yes", false, "跳过确认提示，直接下载校验并更新")
	if err := fs.Parse(args); err != nil {
		return 2
	}
	th := ui.Stdout()
	eth := ui.Stderr()
	fmt.Print(th.Banner(version, "从 GitHub Releases 检查更新"))

	cli := updater.NewClient()
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	info, err := cli.CheckLatest(ctx, version)
	cancel()
	if err != nil {
		if strings.Contains(err.Error(), updater.ErrDevVersion.Error()) {
			fmt.Printf("%s 当前为开发构建（%s），跳过自动更新检查。\n", th.LevelTag("WARN"), th.Dim(version))
			return 0
		}
		fmt.Fprintf(os.Stderr, "%s %s\n", eth.LevelTag("ERR"), eth.Err(err.Error()))
		fmt.Fprintf(os.Stderr, "手动下载地址：%s\n", eth.URL("https://github.com/"+updater.DefaultRepo+"/releases/latest"))
		return 1
	}
	if !info.HasUpdate {
		fmt.Printf("%s 当前已是最新版本：%s（远端最新：%s）\n", th.LevelTag("OK"), th.OK(info.CurrentVersion), th.Bold(info.LatestVersion))
		return 0
	}
	fmt.Printf("发现新版本    ：%s → %s\n", th.Dim(info.CurrentVersion), th.OK(info.LatestVersion))
	if info.AssetSize > 0 {
		sizeMB := float64(info.AssetSize) / (1024 * 1024)
		fmt.Printf("匹配安装包    ：%s（%.2f MB）\n", th.Path(info.AssetName), sizeMB)
	} else {
		fmt.Printf("匹配安装包    ：%s\n", th.Path(info.AssetName))
	}
	fmt.Printf("发布页面      ：%s\n", th.URL(info.ReleaseURL))
	if *checkOnly {
		cmdName, _, _ := currentCLI()
		fmt.Printf("\n运行 %s 即可自动下载、校验 SHA256 并更新。\n", th.Cmd(cmdName+" update"))
		return 0
	}
	if !*yes {
		if !term.IsTerminal(int(os.Stdin.Fd())) {
			fmt.Fprintf(os.Stderr, "%s 非交互终端请添加 --yes 参数确认更新。\n", eth.LevelTag("ERR"))
			return 2
		}
		fmt.Print(th.Key("\n是否立即下载、校验 SHA256 并替换当前程序？[y/N]："))
		ans, _ := bufio.NewReader(os.Stdin).ReadString('\n')
		ans = strings.ToLower(strings.TrimSpace(ans))
		if ans != "y" && ans != "yes" {
			fmt.Println(th.Dim("已取消更新。"))
			return 0
		}
	}
	exe, err := os.Executable()
	if err != nil {
		fmt.Fprintf(os.Stderr, "%s 获取当前程序路径失败：%v\n", eth.LevelTag("ERR"), err)
		return 1
	}
	fmt.Println(th.Dim("正在下载安装包与 SHA256SUMS.txt 并校验完整性..."))
	uctx, ucancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer ucancel()
	if err := cli.Apply(uctx, info, exe); err != nil {
		fmt.Fprintf(os.Stderr, "%s 更新失败：%s\n", eth.LevelTag("ERR"), eth.Err(err.Error()))
		fmt.Fprintf(os.Stderr, "手动下载地址：%s\n", eth.URL(info.ReleaseURL))
		return 1
	}
	cmdName, _, _ := currentCLI()
	fmt.Printf("%s 已成功更新至 %s（路径：%s）。\n", th.LevelTag("OK"), th.OK(info.LatestVersion), th.Path(exe))
	fmt.Printf("下一步：如后台正在运行，请执行 %s 后重新启动以使用新版本。\n", th.Cmd(cmdName+" stop"))
	return 0
}

// cmdProxyGuard is an internal detached watchdog process that waits for the
// parent VPN daemon to exit (including Task Manager kill / SIGKILL / crash)
// and immediately restores or disables any orphaned system proxy.
func cmdProxyGuard(args []string) int {
	fs := flag.NewFlagSet("proxy-guard", flag.ContinueOnError)
	parentPID := fs.Int("parent-pid", 0, "parent daemon PID")
	httpBind := fs.String("http-bind", "", "proxy host:port managed by parent")
	pacURL := fs.String("pac-url", "", "PAC AutoConfigURL managed by parent")
	prevProxy := fs.String("prev-proxy", "", "path to prev-proxy.json backup")
	logPath := fs.String("log", "", "path to events.jsonl")
	if err := fs.Parse(args); err != nil || *parentPID <= 0 || (*httpBind == "" && *pacURL == "") {
		return 2
	}
	_ = proxyguard.WaitForParentExit(*parentPID)
	action, err := proxyguard.RestoreTargetIfOrphaned(*prevProxy, *httpBind, *pacURL, 150*time.Millisecond, sysproxy.Current, sysproxy.Restore, sysproxy.DisableTargetIfMatches)
	if *logPath != "" && (action != "noop" || err != nil) {
		if logger, lErr := obs.New(*logPath, nil, false); lErr == nil {
			if err != nil {
				logger.Error("proxy", "proxy_guard_failed", fmt.Sprintf("orphan proxy cleanup failed (action=%s parent=%d err=%v)", action, *parentPID, err))
			} else {
				logger.Warn("proxy", "proxy_guard_restored", fmt.Sprintf("parent %d exited with proxy/PAC stuck (http=%s pac=%s); watchdog cleaned up (action=%s)", *parentPID, *httpBind, *pacURL, action))
			}
			_ = logger.Close()
		}
	}
	if err != nil {
		return 1
	}
	return 0
}
