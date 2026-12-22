package main

import (
	"strings"
	"testing"
)

func TestFormatStartErrorHint(t *testing.T) {
	cases := []struct {
		err  string
		want string
	}{
		{"CAPTCHA_REQUIRED: visit https://ids.shanghaitech.edu.cn/authserver/login", "图形验证码"},
		{"CAS_AUTH_FAILED: HTTP 401 (您提供的用户名或者密码有误)", "logout"},
		{"AUTH_NO_CREDENTIALS: missing", "shtech-connect login"},
		{"another shtech-connect instance is already running", "status"},
		{"unexpected network error", "doctor"},
	}
	for _, tc := range cases {
		got := formatStartErrorHint(tc.err)
		if !strings.Contains(got, tc.want) {
			t.Fatalf("formatStartErrorHint(%q) = %q, want substring %q", tc.err, got, tc.want)
		}
	}
}

func TestFormatStartErrorHintWithCmd(t *testing.T) {
	got := formatStartErrorHintWithCmd("another shtech-connect instance is already running", `.\shtech-connect.exe`)
	if !strings.Contains(got, `.\shtech-connect.exe status`) || !strings.Contains(got, `.\shtech-connect.exe stop`) {
		t.Fatalf("expected custom Windows prefix in hint, got:\n%s", got)
	}
}
