package cas

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestEncryptPasswordMatchesFIPS197Block(t *testing.T) {
	key, _ := hex.DecodeString("2b7e151628aed2a6abf7158809cf4f3c")
	pt, _ := hex.DecodeString("3243f6a8885a308d313198a2e0370734")
	wantBlock, _ := hex.DecodeString("3925841d02dc09fbdc118597196a0b32")
	iv := make([]byte, 16)
	got, err := EncryptPassword(pt, key, iv)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 32 {
		t.Fatalf("expected 32 bytes (with PKCS#7 block), got %d", len(got))
	}
	if !bytes.Equal(got[:16], wantBlock) {
		t.Fatalf("first block = %x, want %x", got[:16], wantBlock)
	}
}

func TestNormalizeCallback(t *testing.T) {
	res, err := NormalizeCallback("https://vpn.shanghaitech.edu.cn:443/passport/v1/auth/cas?ticket=ST-123", "vpn.shanghaitech.edu.cn")
	if err != nil {
		t.Fatal(err)
	}
	if res.Ticket != "ST-123" {
		t.Fatalf("ticket = %q", res.Ticket)
	}
	if res.CallbackURL != "https://vpn.shanghaitech.edu.cn/passport/v1/auth/cas?ticket=ST-123" {
		t.Fatalf("callback = %q", res.CallbackURL)
	}
	for _, bad := range []string{
		"http://vpn.shanghaitech.edu.cn/passport/v1/auth/cas?ticket=x",
		"https://evil.example/passport/v1/auth/cas?ticket=x",
		"https://vpn.shanghaitech.edu.cn:444/passport/v1/auth/cas?ticket=x",
		"https://vpn.shanghaitech.edu.cn/passport/v1/auth/cas",
	} {
		if _, err := NormalizeCallback(bad, "vpn.shanghaitech.edu.cn"); err == nil {
			t.Fatalf("expected error for %q", bad)
		}
	}
}

func TestLoginWithMockCAS(t *testing.T) {
	captchaNeeded := false
	var submittedUser, submittedPass string
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/authserver/login":
			_, _ = w.Write([]byte(`<form id="pwdFromId"><input id="pwdEncryptSalt" value="1234567890123456"><input name="cllt" value="userNameLogin"><input name="passwordText"></form>`))
		case r.Method == http.MethodGet && r.URL.Path == "/authserver/checkNeedCaptcha.htl":
			if captchaNeeded {
				_, _ = w.Write([]byte(`{"isNeed":true}`))
			} else {
				_, _ = w.Write([]byte(`{"isNeed":false}`))
			}
		case r.Method == http.MethodPost && r.URL.Path == "/authserver/login":
			_ = r.ParseForm()
			submittedUser = r.FormValue("username")
			submittedPass = r.FormValue("password")
			if r.FormValue("passwordText") != "" {
				t.Error("passwordText should be stripped")
			}
			w.Header().Set("Location", "https://vpn.shanghaitech.edu.cn:443/passport/v1/auth/cas?ticket=ST-MOCK")
			w.WriteHeader(http.StatusFound)
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer srv.Close()

	res, err := LoginWithBase(context.Background(), srv.URL, srv.URL+"/authserver/login", "2026000001", "secret-pw", "vpn.shanghaitech.edu.cn", srv.Client().Transport)
	if err != nil {
		t.Fatalf("LoginWithBase error = %v", err)
	}
	if res.Ticket != "ST-MOCK" || submittedUser != "2026000001" {
		t.Fatalf("unexpected result: %+v user=%q", res, submittedUser)
	}
	if decoded, err := base64.StdEncoding.DecodeString(submittedPass); err != nil || len(decoded)%16 != 0 {
		t.Fatalf("submitted password not valid AES-CBC base64: %v len=%d", err, len(decoded))
	}

	captchaNeeded = true
	_, err = LoginWithBase(context.Background(), srv.URL, srv.URL+"/authserver/login", "2026000001", "secret-pw", "vpn.shanghaitech.edu.cn", srv.Client().Transport)
	if !errors.Is(err, ErrCaptchaRequired) {
		t.Fatalf("expected ErrCaptchaRequired, got %v", err)
	}
	if !strings.Contains(err.Error(), srv.URL) {
		t.Fatalf("expected login URL in error: %v", err)
	}
}

func TestLoginReportsAuthFailedAndErrorTipWithoutRedirect(t *testing.T) {
	status := http.StatusUnauthorized
	body := `<html><body><span id="showErrorTip">您提供的用户名或者密码有误</span></body></html>`
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/authserver/login":
			_, _ = w.Write([]byte(`<form id="pwdFromId"><input id="pwdEncryptSalt" value="1234567890123456"><input name="cllt" value="userNameLogin"><input name="passwordText"></form>`))
		case r.Method == http.MethodGet && r.URL.Path == "/authserver/checkNeedCaptcha.htl":
			_, _ = w.Write([]byte(`{"isNeed":false}`))
		case r.Method == http.MethodPost && r.URL.Path == "/authserver/login":
			w.WriteHeader(status)
			_, _ = w.Write([]byte(body))
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer srv.Close()

	_, err := LoginWithBase(context.Background(), srv.URL, srv.URL+"/authserver/login", "2026000001", "wrong-pw", "vpn.shanghaitech.edu.cn", srv.Client().Transport)
	if !errors.Is(err, ErrAuthFailed) {
		t.Fatalf("expected ErrAuthFailed, got %v", err)
	}
	if !strings.Contains(err.Error(), "HTTP 401") || !strings.Contains(err.Error(), "您提供的用户名或者密码有误") {
		t.Fatalf("expected status and showErrorTip in error, got %v", err)
	}

	status = http.StatusOK
	body = `<html><body>no tip here</body></html>`
	_, err = LoginWithBase(context.Background(), srv.URL, srv.URL+"/authserver/login", "2026000001", "wrong-pw", "vpn.shanghaitech.edu.cn", srv.Client().Transport)
	if !errors.Is(err, ErrAuthFailed) || !strings.Contains(err.Error(), "HTTP 200") {
		t.Fatalf("expected ErrAuthFailed HTTP 200, got %v", err)
	}
}
