package obs

import (
	"bufio"
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"time"

	"github.com/mythologyli/zju-connect/internal/shtech/ui"
)

const (
	MaxLogBytes   = 2 * 1024 * 1024
	MaxLogBackups = 5
)

var secretPatterns = []*regexp.Regexp{
	regexp.MustCompile(`(?i)(password|passwd|pwd|secret|signkey|sign_key|sid|deviceid|device_id|ticket|twfid|cookie|set-cookie|authorization|token|smscode|sms_code)(\s*[:=]\s*"?)([^"\s&,;]+)`),
	regexp.MustCompile(`(?i)(ticket=)([^&\s]+)`),
}

// Redact removes credential/session secrets before writing logs or printing.
func Redact(input string) string {
	out := input
	for _, re := range secretPatterns {
		out = re.ReplaceAllString(out, `${1}${2}***REDACTED***`)
	}
	return out
}

func NewTraceID() string {
	var b [4]byte
	if _, err := rand.Read(b[:]); err != nil {
		return fmt.Sprintf("%x", time.Now().UnixNano()&0xffffffff)
	}
	return hex.EncodeToString(b[:])
}

type rotatingWriter struct {
	mu      sync.Mutex
	path    string
	file    *os.File
	size    int64
	maxSize int64
	backups int
}

func newRotatingWriter(path string, maxSize int64, backups int) (*rotatingWriter, error) {
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return nil, err
	}
	w := &rotatingWriter{path: path, maxSize: maxSize, backups: backups}
	if err := w.open(); err != nil {
		return nil, err
	}
	return w, nil
}

func (w *rotatingWriter) open() error {
	f, err := os.OpenFile(w.path, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o600)
	if err != nil {
		return err
	}
	info, err := f.Stat()
	if err != nil {
		_ = f.Close()
		return err
	}
	w.file = f
	w.size = info.Size()
	return nil
}

func (w *rotatingWriter) Write(p []byte) (int, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.size+int64(len(p)) > w.maxSize {
		_ = w.rotateLocked()
	}
	n, err := w.file.Write(p)
	w.size += int64(n)
	return n, err
}

func (w *rotatingWriter) rotateLocked() error {
	if w.file != nil {
		_ = w.file.Close()
		w.file = nil
	}
	for i := w.backups; i >= 1; i-- {
		dst := fmt.Sprintf("%s.%d", w.path, i)
		if i == w.backups {
			_ = os.Remove(dst)
		}
		src := w.path
		if i > 1 {
			src = fmt.Sprintf("%s.%d", w.path, i-1)
		}
		if _, err := os.Stat(src); err == nil {
			_ = os.Rename(src, dst)
		}
	}
	return w.open()
}

func (w *rotatingWriter) Close() error {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.file != nil {
		err := w.file.Close()
		w.file = nil
		return err
	}
	return nil
}

type Event struct {
	TS         string         `json:"ts"`
	Level      string         `json:"level"`
	Component  string         `json:"component,omitempty"`
	Event      string         `json:"event,omitempty"`
	Msg        string         `json:"msg"`
	TraceID    string         `json:"trace_id,omitempty"`
	DurationMS *int64         `json:"duration_ms,omitempty"`
	Err        string         `json:"err,omitempty"`
	Attrs      map[string]any `json:"attrs,omitempty"`
}

type Logger struct {
	mu      sync.Mutex
	file    *rotatingWriter
	console io.Writer
	theme   ui.Theme
	minLvl  slog.Level
	debug   bool
	slog    *slog.Logger
}

func New(logPath string, console io.Writer, debug bool) (*Logger, error) {
	if console == nil {
		console = io.Discard
	}
	minLvl := slog.LevelInfo
	if debug {
		minLvl = slog.LevelDebug
	}
	rw, err := newRotatingWriter(logPath, MaxLogBytes, MaxLogBackups)
	if err != nil {
		return nil, err
	}
	l := &Logger{
		file:    rw,
		console: console,
		theme:   ui.ForWriter(console),
		minLvl:  minLvl,
		debug:   debug,
	}
	l.slog = slog.New(&dualHandler{logger: l})
	return l, nil
}

func (l *Logger) Close() error {
	if l == nil || l.file == nil {
		return nil
	}
	return l.file.Close()
}

func (l *Logger) Slog() *slog.Logger {
	return l.slog
}

func (l *Logger) Log(level slog.Level, component, event, msg string, attrs ...slog.Attr) {
	if l == nil || level < l.minLvl {
		return
	}
	record := slog.NewRecord(time.Now(), level, msg, 0)
	if component != "" {
		record.AddAttrs(slog.String("component", component))
	}
	if event != "" {
		record.AddAttrs(slog.String("event", event))
	}
	record.AddAttrs(attrs...)
	_ = l.slog.Handler().Handle(context.Background(), record)
}

func (l *Logger) Info(component, event, msg string, attrs ...slog.Attr) {
	l.Log(slog.LevelInfo, component, event, msg, attrs...)
}

func (l *Logger) Warn(component, event, msg string, attrs ...slog.Attr) {
	l.Log(slog.LevelWarn, component, event, msg, attrs...)
}

func (l *Logger) Error(component, event, msg string, attrs ...slog.Attr) {
	l.Log(slog.LevelError, component, event, msg, attrs...)
}

func (l *Logger) Debug(component, event, msg string, attrs ...slog.Attr) {
	l.Log(slog.LevelDebug, component, event, msg, attrs...)
}

// BridgeWriter adapts upstream stdlib/log output into structured redacted events.
func (l *Logger) BridgeWriter(defaultComponent string) io.Writer {
	return &lineBridge{logger: l, defaultComponent: defaultComponent}
}

type lineBridge struct {
	mu               sync.Mutex
	buf              string
	logger           *Logger
	defaultComponent string
}

func (b *lineBridge) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.buf += string(p)
	for {
		idx := strings.IndexByte(b.buf, '\n')
		if idx < 0 {
			break
		}
		line := strings.TrimRight(b.buf[:idx], "\r")
		b.buf = b.buf[idx+1:]
		if strings.TrimSpace(line) == "" {
			continue
		}
		level, comp, event := classifyUpstreamLine(line, b.defaultComponent)
		b.logger.Log(level, comp, event, line)
	}
	return len(p), nil
}

func classifyUpstreamLine(line, fallbackComp string) (slog.Level, string, string) {
	lower := strings.ToLower(line)
	comp := fallbackComp
	switch {
	case strings.Contains(line, "[SOCKS5]"):
		comp = "socks5"
	case strings.Contains(lower, "keepalive"):
		comp = "keepalive"
	case strings.Contains(lower, "best node") || strings.Contains(lower, "node group") || strings.Contains(lower, "atrust node"):
		comp = "node"
	case strings.Contains(lower, "dns") || strings.Contains(lower, "resolve ") || strings.Contains(lower, "fake-ip"):
		comp = "dns"
	case strings.Contains(lower, "login") || strings.Contains(lower, "cas") || strings.Contains(lower, "sms"):
		comp = "auth"
	case strings.Contains(lower, "http server") || strings.Contains(lower, "http proxy"):
		comp = "http"
	case strings.Contains(lower, "underlay"):
		comp = "underlay"
	}

	level := slog.LevelInfo
	event := "upstream"
	switch {
	case strings.Contains(lower, "fake-ip") || strings.Contains(lower, "keeping previous"):
		level = slog.LevelWarn
		event = "warn"
	case strings.Contains(lower, "[e]:") || strings.Contains(lower, "failed") || strings.Contains(lower, "error:") || strings.Contains(lower, "no available atrust node"):
		level = slog.LevelError
		event = "error"
	case strings.Contains(lower, "warn"):
		level = slog.LevelWarn
		event = "warn"
	case strings.HasPrefix(line, "20") && strings.Contains(line, " -> "):
		level = slog.LevelDebug
		event = "route"
	}
	return level, comp, event
}

type dualHandler struct {
	logger *Logger
	attrs  []slog.Attr
	group  string
}

func (h *dualHandler) Enabled(_ context.Context, level slog.Level) bool {
	return level >= h.logger.minLvl
}

func (h *dualHandler) WithAttrs(attrs []slog.Attr) slog.Handler {
	merged := make([]slog.Attr, 0, len(h.attrs)+len(attrs))
	merged = append(merged, h.attrs...)
	merged = append(merged, attrs...)
	return &dualHandler{logger: h.logger, attrs: merged, group: h.group}
}

func (h *dualHandler) WithGroup(name string) slog.Handler {
	return &dualHandler{logger: h.logger, attrs: h.attrs, group: name}
}

func (h *dualHandler) Handle(_ context.Context, r slog.Record) error {
	ev := Event{
		TS:    r.Time.Format("2006-01-02T15:04:05.000Z07:00"),
		Level: levelShort(r.Level),
		Msg:   Redact(r.Message),
	}
	attrs := map[string]any{}
	collect := func(a slog.Attr) {
		val := a.Value.Resolve()
		str := ""
		switch val.Kind() {
		case slog.KindString:
			str = Redact(val.String())
		case slog.KindInt64:
			if a.Key == "duration_ms" {
				d := val.Int64()
				ev.DurationMS = &d
				return
			}
			attrs[a.Key] = val.Int64()
			return
		default:
			str = Redact(fmt.Sprint(val.Any()))
		}
		switch a.Key {
		case "component":
			ev.Component = str
		case "event":
			ev.Event = str
		case "trace_id":
			ev.TraceID = str
		case "err":
			ev.Err = str
		default:
			if isSensitiveKey(a.Key) {
				attrs[a.Key] = "***REDACTED***"
			} else {
				attrs[a.Key] = str
			}
		}
	}
	for _, a := range h.attrs {
		collect(a)
	}
	r.Attrs(func(a slog.Attr) bool {
		collect(a)
		return true
	})
	if len(attrs) > 0 {
		ev.Attrs = attrs
	}

	line, _ := json.Marshal(ev)
	line = append(line, '\n')
	_, _ = h.logger.file.Write(line)

	h.logger.mu.Lock()
	defer h.logger.mu.Unlock()
	th := h.logger.theme
	tsShort := th.Dim(r.Time.Format("15:04:05"))
	compPart := ""
	if ev.Component != "" {
		compPart = th.Component(ev.Component) + " "
	}
	extra := ""
	if ev.Event != "" && ev.Event != "upstream" {
		extra += th.Dim(fmt.Sprintf(" (%s)", ev.Event))
	}
	if ev.Err != "" {
		extra += " " + th.Err(fmt.Sprintf("err=%q", ev.Err))
	}
	if ev.DurationMS != nil {
		extra += th.Dim(fmt.Sprintf(" dur=%dms", *ev.DurationMS))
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
	_, _ = fmt.Fprintf(h.logger.console, "%s %s %s%s%s\n", tsShort, th.LevelTag(ev.Level), compPart, msg, extra)
	return nil
}

func isSensitiveKey(key string) bool {
	k := strings.ToLower(key)
	for _, bad := range []string{"password", "passwd", "secret", "token", "sid", "cookie", "ticket", "signkey", "sign_key", "sms"} {
		if strings.Contains(k, bad) {
			return true
		}
	}
	return false
}

func levelShort(l slog.Level) string {
	switch {
	case l >= slog.LevelError:
		return "ERR"
	case l >= slog.LevelWarn:
		return "WARN"
	case l >= slog.LevelInfo:
		return "INFO"
	default:
		return "DBG"
	}
}

func levelRank(name string) int {
	switch strings.ToUpper(strings.TrimSpace(name)) {
	case "ERR", "ERROR":
		return 3
	case "WARN", "WARNING":
		return 2
	case "INFO":
		return 1
	case "DBG", "DEBUG":
		return 0
	default:
		return 0
	}
}

type Query struct {
	MinLevel  string
	Component string
	Since     time.Duration
	Tail      int
}

func ReadEvents(logPath string, q Query) ([]Event, error) {
	paths := []string{}
	for i := MaxLogBackups; i >= 1; i-- {
		p := fmt.Sprintf("%s.%d", logPath, i)
		if _, err := os.Stat(p); err == nil {
			paths = append(paths, p)
		}
	}
	paths = append(paths, logPath)

	minRank := levelRank(q.MinLevel)
	var cutoff time.Time
	if q.Since > 0 {
		cutoff = time.Now().Add(-q.Since)
	}
	compFilter := strings.ToLower(strings.TrimSpace(q.Component))
	var results []Event
	for _, p := range paths {
		f, err := os.Open(p)
		if err != nil {
			if os.IsNotExist(err) {
				continue
			}
			return nil, err
		}
		scanner := bufio.NewScanner(f)
		scanner.Buffer(make([]byte, 64*1024), 1024*1024)
		for scanner.Scan() {
			var ev Event
			if err := json.Unmarshal(scanner.Bytes(), &ev); err != nil {
				continue
			}
			if q.MinLevel != "" && levelRank(ev.Level) < minRank {
				continue
			}
			if compFilter != "" && strings.ToLower(ev.Component) != compFilter {
				continue
			}
			if !cutoff.IsZero() {
				if parsed, err := time.Parse("2006-01-02T15:04:05.000Z07:00", ev.TS); err == nil && parsed.Before(cutoff) {
					continue
				}
			}
			results = append(results, ev)
		}
		_ = f.Close()
	}
	if q.Tail > 0 && len(results) > q.Tail {
		results = results[len(results)-q.Tail:]
	}
	return results, nil
}
