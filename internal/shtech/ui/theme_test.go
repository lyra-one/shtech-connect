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
