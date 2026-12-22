package ui

import (
	"fmt"
	"io"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"runtime"
	"strings"

	"golang.org/x/term"
)

const (
	reset      = "\x1b[0m"
	bold       = "\x1b[1m"
	dim        = "\x1b[2m"
	brandRed   = "\x1b[1;38;5;160m" // ShanghaiTech Burgundy-inspired readable red
	accentGold = "\x1b[38;5;172m"   // Warm champagne-amber accent
	greenBold  = "\x1b[1;32m"
	yellowBold = "\x1b[1;33m"
	redBold    = "\x1b[1;31m"
	cyan       = "\x1b[36m"
	cyanBold   = "\x1b[1;36m"
	magenta    = "\x1b[35m"
	blue       = "\x1b[34m"
)

// Theme formats terminal output with a cohesive ShanghaiTech-inspired palette.
// When disabled (non-TTY, NO_COLOR, TERM=dumb), all methods return plain text.
type Theme struct {
	enabled bool
}

func New(enabled bool) Theme {
	return Theme{enabled: enabled}
}

func ForWriter(w io.Writer) Theme {
	if fc := os.Getenv("FORCE_COLOR"); fc != "" && fc != "0" {
		return Theme{enabled: true}
	}
	if os.Getenv("NO_COLOR") != "" || os.Getenv("TERM") == "dumb" {
		return Theme{enabled: false}
	}
	f, ok := w.(*os.File)
	if !ok || !term.IsTerminal(int(f.Fd())) {
		return Theme{enabled: false}
	}
	return Theme{enabled: enableVT(f)}
}

func Stdout() Theme { return ForWriter(os.Stdout) }
func Stderr() Theme { return ForWriter(os.Stderr) }

func (t Theme) Enabled() bool { return t.enabled }

func (t Theme) wrap(code, s string) string {
	if !t.enabled || s == "" {
		return s
	}
	return code + s + reset
}

func (t Theme) Brand(s string) string  { return t.wrap(brandRed, s) }
func (t Theme) Bold(s string) string   { return t.wrap(bold, s) }
func (t Theme) Dim(s string) string    { return t.wrap(dim, s) }
func (t Theme) Accent(s string) string { return t.wrap(accentGold, s) }
func (t Theme) OK(s string) string     { return t.wrap(greenBold, s) }
func (t Theme) Warn(s string) string   { return t.wrap(yellowBold, s) }
func (t Theme) Err(s string) string    { return t.wrap(redBold, s) }
func (t Theme) Info(s string) string   { return t.wrap(cyanBold, s) }
func (t Theme) URL(s string) string    { return t.wrap(cyan, s) }
func (t Theme) Path(s string) string   { return t.wrap(cyan, s) }
func (t Theme) Cmd(s string) string    { return t.wrap(accentGold, s) }
func (t Theme) Key(s string) string    { return t.wrap(bold, s) }

// Component colors log component tags consistently for quick visual scanning.
func (t Theme) Component(name string) string {
	if name == "" {
		return ""
	}
	switch strings.ToLower(name) {
	case "engine":
		return t.wrap(brandRed, "["+name+"]")
	case "auth", "cas":
		return t.wrap(magenta, "["+name+"]")
	case "node", "probe":
		return t.wrap(cyan, "["+name+"]")
	case "proxy", "clash", "dns":
		return t.wrap(blue, "["+name+"]")
	case "keepalive":
		return t.wrap(greenBold, "["+name+"]")
	default:
		return t.wrap(dim, "["+name+"]")
	}
}

func (t Theme) LevelTag(level string) string {
	upper := strings.ToUpper(strings.TrimSpace(level))
	switch upper {
	case "ERR", "ERROR", "FAIL":
		return t.Err("[" + pad4(upper) + "]")
	case "WARN", "WARNING", "DEGRADED":
		return t.Warn("[" + pad4(upper) + "]")
	case "PASS", "OK", "HEALTHY":
		return t.OK("[" + pad4(upper) + "]")
	case "INFO":
		return t.Info("[INFO]")
	case "DBG", "DEBUG":
		return t.Dim("[DBG ]")
	default:
		return "[" + pad4(upper) + "]"
	}
}

func (t Theme) StateText(state string) string {
	switch strings.ToUpper(strings.TrimSpace(state)) {
	case "HEALTHY", "OK", "正常":
		return t.OK(state)
	case "DEGRADED", "RECOVERING", "AUTH", "CONNECTING":
		return t.Warn(state)
	case "FAILED", "异常":
		return t.Err(state)
	default:
		return t.Dim(state)
	}
}

func pad4(s string) string {
	if len(s) >= 4 {
		return s
	}
	return s + strings.Repeat(" ", 4-len(s))
}

func (t Theme) Rule() string {
	return t.Dim(strings.Repeat("─", 56))
}

// Banner renders a compact ShanghaiTech-accented header for CLI startup.
func (t Theme) Banner(version, subtitle string) string {
	var b strings.Builder
	title := fmt.Sprintf("  ◆ %s %s", t.Brand("shtech-connect"), t.Accent(version))
	b.WriteString(t.Rule() + "\n")
	b.WriteString(title + "\n")
	if subtitle != "" {
		b.WriteString("    " + t.Dim(subtitle) + "\n")
	}
	b.WriteString(t.Rule() + "\n")
	return b.String()
}

// StartGuide returns concise operator steps printed to stdout at startup.
func (t Theme) StartGuide(httpBind, socksBind, proxyMode, logPath string) string {
	return t.StartGuideWithCmd("shtech-connect", httpBind, socksBind, proxyMode, logPath)
}

// StartGuideWithCmd renders startup operator steps using cmd as the CLI invocation prefix.
func (t Theme) StartGuideWithCmd(cmd, httpBind, socksBind, proxyMode, logPath string) string {
	if cmd == "" {
		cmd = "shtech-connect"
	}
	var b strings.Builder
	b.WriteString(t.Key("快速操作指引") + "\n")
	b.WriteString(fmt.Sprintf("  %s 本地代理  HTTP %s | SOCKS5 %s（策略：%s）\n",
		t.Accent("1."), t.URL("http://"+httpBind), t.URL("socks5://"+socksBind), t.Bold(proxyMode)))
	b.WriteString(fmt.Sprintf("  %s 查看状态  %s   环境体检  %s\n",
		t.Accent("2."), t.Cmd(cmd+" status"), t.Cmd(cmd+" doctor")))
	b.WriteString(fmt.Sprintf("  %s 查错日志  %s\n",
		t.Accent("3."), t.Cmd(cmd+" logs --level warn --tail 50")))
	b.WriteString(fmt.Sprintf("  %s 授信设备  %s  （首次短信登录后自动尝试绑定）\n",
		t.Accent("4."), t.Cmd(cmd+" trust status")))
	b.WriteString(fmt.Sprintf("  %s 优雅停止  按 %s 或另开终端运行 %s（自动恢复系统代理）\n",
		t.Accent("5."), t.Bold("Ctrl+C"), t.Cmd(cmd+" stop")))
	b.WriteString(fmt.Sprintf("  %s 日志文件  %s\n", t.Accent("•"), t.Path(logPath)))
	b.WriteString(t.Rule() + "\n")
	return b.String()
}

// FormatInvokeCommand returns how the user should invoke this CLI from a shell.
// When shtech-connect is resolvable via PATH it returns "shtech-connect";
// otherwise it returns a relative invocation (".\shtech-connect.exe" on Windows,
// "./shtech-connect" on Unix).
func FormatInvokeCommand(goos string, inPath bool, exeName string) string {
	if inPath {
		return "shtech-connect"
	}
	name := "shtech-connect"
	if goos == "windows" {
		name = "shtech-connect.exe"
	}
	trimmed := strings.TrimSpace(exeName)
	lower := strings.ToLower(trimmed)
	if trimmed != "" && trimmed != "." && strings.Contains(lower, "shtech-connect") &&
		!strings.HasSuffix(lower, ".test") && !strings.HasSuffix(lower, ".test.exe") {
		name = trimmed
	}
	if goos == "windows" {
		return `.\` + name
	}
	return "./" + name
}

// InvokeCommand checks whether "shtech-connect" is resolvable via PATH (ignoring
// current-directory hits that PowerShell refuses to run) and returns the best
// command prefix to print in hints.
func InvokeCommand(exePath string) (string, bool) {
	if _, err := exec.LookPath("shtech-connect"); err == nil {
		return "shtech-connect", true
	}
	exeName := ""
	if exePath != "" {
		exeName = filepath.Base(exePath)
	}
	return FormatInvokeCommand(runtime.GOOS, false, exeName), false
}

// splitDirBase splits exePath using the separator conventions of goos rather than
// the host OS, keeping PathHint deterministic across platforms and tests.
func splitDirBase(goos, exePath string) (dir, base string) {
	if exePath == "" {
		return "", ""
	}
	if goos == "windows" {
		norm := strings.ReplaceAll(exePath, `\`, "/")
		idx := strings.LastIndex(norm, "/")
		if idx < 0 {
			return "", exePath
		}
		d := exePath[:idx]
		if len(d) == 2 && d[1] == ':' {
			d += `\`
		}
		return d, exePath[idx+1:]
	}
	return path.Dir(exePath), path.Base(exePath)
}

// PathHint returns a short hint explaining how to run the binary when it is not on PATH.
func PathHint(goos string, inPath bool, exePath string) string {
	if inPath {
		return ""
	}
	dir, exeName := splitDirBase(goos, exePath)
	cmd := FormatInvokeCommand(goos, false, exeName)
	if goos == "windows" {
		if dir != "" && dir != "." {
			return fmt.Sprintf("PowerShell 提示：当前未将 shtech-connect 加入 PATH；请先执行 cd \"%s\" 再运行 %s（如 %s stop），或按 README 加入用户 PATH。", dir, cmd, cmd)
		}
		return fmt.Sprintf("PowerShell 提示：当前未将 shtech-connect 加入 PATH；请进入解压目录后使用 %s（如 %s stop），或按 README 加入用户 PATH。", cmd, cmd)
	}
	if dir != "" && dir != "." {
		return fmt.Sprintf("提示：当前未将 shtech-connect 加入 PATH；请先执行 cd %q 再运行 %s，或安装到 ~/.local/bin。", dir, cmd)
	}
	return fmt.Sprintf("提示：当前未将 shtech-connect 加入 PATH；请使用 %s，或安装到 ~/.local/bin。", cmd)
}

// CurrentPathHint formats PathHint for the current runtime.GOOS.
func CurrentPathHint(exePath string, inPath bool) string {
	return PathHint(runtime.GOOS, inPath, exePath)
}
