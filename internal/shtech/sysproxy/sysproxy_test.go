//go:build darwin || windows

package sysproxy

import (
	"os"
	"path/filepath"
	"testing"
)

func TestRestoreMovesAsideCorruptBackup(t *testing.T) {
	dir := t.TempDir()
	prevFile := filepath.Join(dir, "prev-proxy.json")
	if err := os.WriteFile(prevFile, []byte(`{"enabled":true,"server":`), 0o600); err != nil {
		t.Fatal(err)
	}
	restored, err := Restore(prevFile)
	if restored {
		t.Fatal("corrupt prev-proxy.json must not report restored=true")
	}
	if err == nil {
		t.Fatal("expected error when prev-proxy.json is corrupt")
	}
	if _, statErr := os.Stat(prevFile); !os.IsNotExist(statErr) {
		t.Fatalf("expected corrupt prev-proxy.json to be moved aside, stat err=%v", statErr)
	}
	matches, _ := filepath.Glob(prevFile + ".corrupt-*")
	if len(matches) != 1 {
		t.Fatalf("expected 1 corrupt backup copy, got %v", matches)
	}
	// Calling Restore again should be a clean no-op (not stuck).
	if restored2, err2 := Restore(prevFile); restored2 || err2 != nil {
		t.Fatalf("second Restore after cleanup = (%v, %v), want (false, nil)", restored2, err2)
	}
}
