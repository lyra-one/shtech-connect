package hook_func

import (
	"context"
	"testing"
)

func TestResetTerminalFuncsClearsOldClosures(t *testing.T) {
	t.Cleanup(ResetTerminalFuncs)
	ResetTerminalFuncs()

	oldRuns := 0
	RegisterTerminalFunc("old", func(context.Context) error {
		oldRuns++
		return nil
	})
	if errs := ExecTerminalFunc(context.Background()); len(errs) != 0 {
		t.Fatalf("unexpected errors: %v", errs)
	}
	if oldRuns != 1 || !IsTerminal() {
		t.Fatalf("oldRuns=%d IsTerminal=%v, want 1 and true", oldRuns, IsTerminal())
	}

	ResetTerminalFuncs()
	if IsTerminal() {
		t.Fatal("expected IsTerminal() to be false after ResetTerminalFuncs()")
	}

	newRuns := 0
	RegisterTerminalFunc("new", func(context.Context) error {
		newRuns++
		return nil
	})
	if errs := ExecTerminalFunc(context.Background()); len(errs) != 0 {
		t.Fatalf("unexpected errors after reset: %v", errs)
	}
	if oldRuns != 1 || newRuns != 1 {
		t.Fatalf("oldRuns=%d newRuns=%d, want 1 and 1 (stale closure must not re-run)", oldRuns, newRuns)
	}
}
