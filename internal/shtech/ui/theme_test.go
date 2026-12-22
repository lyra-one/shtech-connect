package ui

import (
	"strings"
	"testing"
)

func TestThemePlainModeHasNoANSI(t *testing.T) {
	th := New(false)
	out := th.Banner("v0.1.9", "上科大 aTrust") +
		th.StartGuide("127.0.0.1:11081", "127.0.0.1:11080", "auto", "/tmp/events.jsonl") +
		th.LevelTag("PASS") + th.LevelTag("WARN") + th.LevelTag("ERR") + th.Component("engine")
	if strings.Contains(out, "\x1b[") {
		t.Fatalf("plain mode emitted ANSI escape codes: %q", out)
	}
	for _, want := range []string{"shtech-connect", "v0.1.9", "127.0.0.1:11081", "shtech-connect status", "shtech-connect stop", "/tmp/events.jsonl"} {
		if !strings.Contains(out, want) {
			t.Fatalf("expected %q in output:\n%s", want, out)
		}
	}
}

func TestThemeColoredModeUsesAndResetsANSI(t *testing.T) {
	th := New(true)
	got := th.Brand("shtech-connect")
	if !strings.Contains(got, "\x1b[") || !strings.HasSuffix(got, "\x1b[0m") {
		t.Fatalf("expected ANSI wrapping and reset, got %q", got)
	}
	if !strings.Contains(th.LevelTag("WARN"), "\x1b[") {
		t.Fatal("expected colored WARN tag")
	}
}

func TestFormatInvokeCommand(t *testing.T) {
	cases := []struct {
		goos    string
		inPath  bool
		exeName string
		want    string
	}{
		{"windows", true, "shtech-connect.exe", "shtech-connect"},
		{"windows", false, "", `.\shtech-connect.exe`},
		{"windows", false, "shtech-connect.exe", `.\shtech-connect.exe`},
		{"windows", false, "shtech-connect-windows-amd64.exe", `.\shtech-connect-windows-amd64.exe`},
		{"windows", false, "main.exe", `.\shtech-connect.exe`},
		{"windows", false, "shtech-connect.test.exe", `.\shtech-connect.exe`},
		{"darwin", true, "shtech-connect", "shtech-connect"},
		{"darwin", false, "", "./shtech-connect"},
		{"linux", false, "shtech-connect-linux-amd64", "./shtech-connect-linux-amd64"},
	}
	for _, tc := range cases {
		if got := FormatInvokeCommand(tc.goos, tc.inPath, tc.exeName); got != tc.want {
			t.Errorf("FormatInvokeCommand(%q, %v, %q) = %q, want %q", tc.goos, tc.inPath, tc.exeName, got, tc.want)
		}
	}
}

func TestPathHintAndStartGuideWithCmd(t *testing.T) {
	if got := PathHint("windows", true, `C:\bin\shtech-connect.exe`); got != "" {
		t.Fatalf("expected empty hint when on PATH, got %q", got)
	}
	winHint := PathHint("windows", false, "")
	if !strings.Contains(winHint, `.\shtech-connect.exe stop`) || !strings.Contains(winHint, "PATH") {
		t.Fatalf("unexpected Windows hint: %q", winHint)
	}
	winDirHint := PathHint("windows", false, `C:\Users\demo\shtech-connect.exe`)
	if !strings.Contains(winDirHint, `cd "C:\Users\demo"`) || !strings.Contains(winDirHint, `.\shtech-connect.exe`) {
		t.Fatalf("unexpected Windows dir hint: %q", winDirHint)
	}
	unixHint := PathHint("darwin", false, "/tmp/demo/shtech-connect")
	if !strings.Contains(unixHint, `cd "/tmp/demo"`) || !strings.Contains(unixHint, "./shtech-connect") {
		t.Fatalf("unexpected Unix hint: %q", unixHint)
	}
	guide := New(false).StartGuideWithCmd(`.\shtech-connect.exe`, "127.0.0.1:11081", "127.0.0.1:11080", "auto", `C:\log\events.jsonl`)
	if !strings.Contains(guide, `.\shtech-connect.exe status`) || !strings.Contains(guide, `.\shtech-connect.exe stop`) {
		t.Fatalf("StartGuideWithCmd did not propagate prefix:\n%s", guide)
	}
}
