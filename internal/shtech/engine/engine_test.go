package engine

import (
	"log/slog"
	"testing"
)

func TestStateLevelSeverity(t *testing.T) {
	if got := stateLevel(StateFailed); got != slog.LevelError {
		t.Fatalf("StateFailed level = %v, want Error", got)
	}
	if got := stateLevel(StateDegraded); got != slog.LevelWarn {
		t.Fatalf("StateDegraded level = %v, want Warn", got)
	}
	if got := stateLevel(StateHealthy); got != slog.LevelInfo {
		t.Fatalf("StateHealthy level = %v, want Info", got)
	}
}
