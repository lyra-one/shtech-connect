package obs

import (
	"bytes"
	"path/filepath"
	"strings"
	"testing"
)

func TestRedactMasksSecrets(t *testing.T) {
	in := `SID: ABCDEF12345, SignKey: DEADBEEF, password=MySecret123, url=https://vpn.shanghaitech.edu.cn/passport/v1/auth/cas?ticket=ST-999`
	out := Redact(in)
	for _, leaked := range []string{"ABCDEF12345", "DEADBEEF", "MySecret123", "ST-999"} {
		if strings.Contains(out, leaked) {
			t.Fatalf("secret %q leaked in %q", leaked, out)
		}
	}
	if !strings.Contains(out, "***REDACTED***") {
		t.Fatalf("expected redaction marker in %q", out)
	}
}

func TestLoggerWritesAndFiltersJSONL(t *testing.T) {
	dir := t.TempDir()
	logFile := filepath.Join(dir, "events.jsonl")
	var console bytes.Buffer
	logger, err := New(logFile, &console, false)
	if err != nil {
		t.Fatal(err)
	}
	defer logger.Close()

	logger.Info("engine", "boot", "started")
	logger.Warn("node", "stale_kept", "SID: SHOULDNOTAPPEAR keeping previous node")
	logger.Error("dns", "dns_fail", "upstream timeout")

	if strings.Contains(console.String(), "SHOULDNOTAPPEAR") {
		t.Fatalf("secret leaked to console: %s", console.String())
	}
	warns, err := ReadEvents(logFile, Query{MinLevel: "warn", Tail: 10})
	if err != nil {
		t.Fatal(err)
	}
	if len(warns) != 2 {
		t.Fatalf("expected 2 warn/err events, got %d", len(warns))
	}
	nodeOnly, err := ReadEvents(logFile, Query{Component: "node"})
	if err != nil {
		t.Fatal(err)
	}
	if len(nodeOnly) != 1 || strings.Contains(nodeOnly[0].Msg, "SHOULDNOTAPPEAR") {
		t.Fatalf("unexpected node events: %+v", nodeOnly)
	}
}
