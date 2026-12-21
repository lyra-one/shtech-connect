package ui

import (
	"fmt"
	"io"
	"os"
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
	var b strings.Builder
	b.WriteString(t.Key("快速操作指引") + "\n")
	b.WriteString(fmt.Sprintf("  %s 本地代理  HTTP %s | SOCKS5 %s（策略：%s）\n",
		t.Accent("1."), t.URL("http://"+httpBind), t.URL("socks5://"+socksBind), t.Bold(proxyMode)))
	b.WriteString(fmt.Sprintf("  %s 查看状态  %s   环境体检  %s\n",
		t.Accent("2."), t.Cmd("shtech-connect status"), t.Cmd("shtech-connect doctor")))
	b.WriteString(fmt.Sprintf("  %s 查错日志  %s\n",
		t.Accent("3."), t.Cmd("shtech-connect logs --level warn --tail 50")))
	b.WriteString(fmt.Sprintf("  %s 授信设备  %s  （首次短信登录后自动尝试绑定）\n",
		t.Accent("4."), t.Cmd("shtech-connect trust status")))
	b.WriteString(fmt.Sprintf("  %s 优雅停止  按 %s 或另开终端运行 %s（自动恢复系统代理）\n",
		t.Accent("5."), t.Bold("Ctrl+C"), t.Cmd("shtech-connect stop")))
	b.WriteString(fmt.Sprintf("  %s 日志文件  %s\n", t.Accent("•"), t.Path(logPath)))
	b.WriteString(t.Rule() + "\n")
	return b.String()
}
