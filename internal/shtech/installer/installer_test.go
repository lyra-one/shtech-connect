package installer

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func TestMergeAndRemoveWindowsPathPreservesUnexpandedEntries(t *testing.T) {
	raw := `%USERPROFILE%\.cargo\bin;C:\Tools\bin\;`
	updated, changed := MergeWindowsPath(raw, `C:\Users\demo\AppData\Local\Programs\shtech-connect`)
	if !changed {
		t.Fatal("expected change when appending new dir")
	}
	if !strings.Contains(updated, `%USERPROFILE%\.cargo\bin`) {
		t.Fatalf("must preserve unexpanded env vars, got %q", updated)
	}
	if !strings.HasSuffix(updated, `C:\Users\demo\AppData\Local\Programs\shtech-connect`) {
		t.Fatalf("expected appended dir, got %q", updated)
	}

	// Idempotent case-insensitive & trailing backslash check.
	if same, ch := MergeWindowsPath(updated, `c:\users\demo\appdata\local\programs\shtech-connect\`); ch || same != updated {
		t.Fatalf("expected idempotent merge, got (%q, %v)", same, ch)
	}

	removed, rch := RemoveWindowsPath(updated, `C:\USERS\DEMO\APPDATA\LOCAL\PROGRAMS\SHTECH-CONNECT\`)
	if !rch {
		t.Fatal("expected removal to report changed=true")
	}
	if strings.Contains(strings.ToLower(removed), "shtech-connect") {
		t.Fatalf("dir was not removed: %q", removed)
	}
	if !strings.Contains(removed, `%USERPROFILE%\.cargo\bin`) || !strings.Contains(removed, `C:\Tools\bin\`) {
		t.Fatalf("unrelated entries lost: %q", removed)
	}
}

func TestUpdateAndRemoveUnixProfileBlock(t *testing.T) {
	orig := "export EDITOR=vim\n"
	updated, changed := UpdateUnixProfileBlock(orig, `export PATH="$HOME/.local/bin:$PATH"`)
	if !changed || !strings.Contains(updated, unixBlockStart) || !strings.Contains(updated, orig) {
		t.Fatalf("unexpected updated profile:\n%s", updated)
	}
	if again, ch := UpdateUnixProfileBlock(updated, `export PATH="$HOME/.local/bin:$PATH"`); ch || again != updated {
		t.Fatal("expected idempotent profile update")
	}
	cleaned, rch := RemoveUnixProfileBlock(updated)
	if !rch || cleaned != orig {
		t.Fatalf("cleaned profile = %q (changed=%v), want %q", cleaned, rch, orig)
	}
}

func TestIsTransientOrNonLocalPath(t *testing.T) {
	cases := []struct {
		goos string
		path string
		skip bool
	}{
		{"windows", `C:\Users\demo\AppData\Local\Temp\shtech-connect.exe`, true},
		{"windows", `\\fileserver\share\shtech-connect.exe`, true},
		{"windows", `C:\Users\demo\Downloads\shtech-connect\shtech-connect.exe`, runtime.GOOS == "windows" && false},
		{"darwin", "/Volumes/KINGSTON/shtech-connect", true},
		{"darwin", "/tmp/shtech-connect", true},
		{"darwin", "/Users/demo/Downloads/shtech-connect", false},
		{"linux", "/var/tmp/shtech-connect", true},
	}
	for _, tc := range cases {
		got, _ := IsTransientOrNonLocalPath(tc.goos, tc.path)
		if got != tc.skip {
			t.Errorf("IsTransientOrNonLocalPath(%q, %q) = %v, want %v", tc.goos, tc.path, got, tc.skip)
		}
	}
}

func TestPromptStateAndCopyExecutable(t *testing.T) {
	dir := t.TempDir()
	if HasDeclinedPrompt(dir) {
		t.Fatal("fresh stateDir must not be marked declined")
	}
	if err := MarkDeclined(dir); err != nil {
		t.Fatal(err)
	}
	if !HasDeclinedPrompt(dir) {
		t.Fatal("expected declined=true after MarkDeclined")
	}
	if ShouldOfferPrompt(dir, false, "/Users/demo/Downloads/shtech-connect") {
		t.Fatal("must not offer prompt after user declined")
	}
	if ShouldOfferPrompt(t.TempDir(), true, "/Users/demo/Downloads/shtech-connect") {
		t.Fatal("must not offer prompt when already on PATH")
	}

	srcDir := t.TempDir()
	src := filepath.Join(srcDir, "shtech-connect")
	if err := os.WriteFile(src, []byte("binary-payload"), 0o755); err != nil {
		t.Fatal(err)
	}
	dst := filepath.Join(t.TempDir(), "sub", "shtech-connect")
	same, err := CopyExecutable(src, dst)
	if err != nil || same {
		t.Fatalf("CopyExecutable = (%v, %v), want (false, nil)", same, err)
	}
	got, err := os.ReadFile(dst)
	if err != nil || string(got) != "binary-payload" {
		t.Fatalf("copied payload mismatch: %q err=%v", got, err)
	}
	if same2, err2 := CopyExecutable(dst, dst); !same2 || err2 != nil {
		t.Fatalf("self-copy = (%v, %v), want (true, nil)", same2, err2)
	}

	// Simulate clicking a Downloads copy after already installing to DefaultInstallDir
	// while the parent Explorer process still has a stale PATH (inPath=false).
	fakeHome := t.TempDir()
	t.Setenv("HOME", fakeHome)
	t.Setenv("LOCALAPPDATA", filepath.Join(fakeHome, "AppData", "Local"))
	installDir, err := DefaultInstallDir()
	if err != nil {
		t.Fatal(err)
	}
	targetExe := TargetExecutable(installDir, runtime.GOOS)
	if err := os.MkdirAll(filepath.Dir(targetExe), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(targetExe, []byte("installed"), 0o755); err != nil {
		t.Fatal(err)
	}
	state2 := t.TempDir()
	downloadsCopy := filepath.Join(fakeHome, "Downloads", "shtech-connect")
	if shouldOfferPromptWithCheck(state2, false, downloadsCopy, func(string) bool { return true }) {
		t.Fatal("must NOT prompt again when dir is already in live user PATH and target binary exists")
	}
	if err := MarkInstalled(state2, targetExe); err != nil {
		t.Fatal(err)
	}
	if !HasInstalledPrompt(state2) {
		t.Fatal("expected HasInstalledPrompt=true after MarkInstalled")
	}
	if shouldOfferPromptWithCheck(state2, false, downloadsCopy, func(string) bool { return false }) {
		t.Fatal("must NOT prompt again after MarkInstalled when target binary exists")
	}
}
