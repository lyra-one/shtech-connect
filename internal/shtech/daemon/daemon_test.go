package daemon

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestDaemonHelper(t *testing.T) {
	marker := os.Getenv("SHTECH_DAEMON_MARKER")
	if marker == "" {
		return
	}
	_ = os.WriteFile(marker, []byte("ok"), 0o600)
}

func TestSpawnDetachedRunsChild(t *testing.T) {
	marker := filepath.Join(t.TempDir(), "started.txt")
	pid, err := SpawnDetached(os.Args[0], []string{"-test.run=^TestDaemonHelper$"}, []string{"SHTECH_DAEMON_MARKER=" + marker})
	if err != nil {
		t.Fatalf("SpawnDetached() error = %v", err)
	}
	if pid <= 0 {
		t.Fatalf("expected positive child PID, got %d", pid)
	}
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		if data, err := os.ReadFile(marker); err == nil && string(data) == "ok" {
			return
		}
		time.Sleep(25 * time.Millisecond)
	}
	t.Fatalf("detached child (pid=%d) did not create marker %s", pid, marker)
}
