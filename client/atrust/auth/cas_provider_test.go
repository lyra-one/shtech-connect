package auth

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestCASCallbackProviderReplacesInteractivePrompt(t *testing.T) {
	var hitCAS bool
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/passport/v1/auth/cas":
			hitCAS = true
			w.Header().Set("Location", "https://"+r.Host+"/portal/shortcut.html?data=%7B%22ticket%22%3A%22portal-ticket%22%7D")
			w.WriteHeader(http.StatusFound)
		case "/passport/v1/public/authConfig":
			_, _ = w.Write([]byte(`{"code":0,"data":{"nextAuth":"","authInfo":{},"userInfo":{"userName":"u"},"ticket":"portal-ticket"}}`))
		default:
			w.WriteHeader(http.StatusOK)
		}
	}))
	defer srv.Close()

	sess := NewSession(strings.TrimPrefix(srv.URL, "https://"), nil, nil)
	sess.client = srv.Client()

	called := false
	provider := func(loginURL string) (string, error) {
		called = true
		return srv.URL + "/passport/v1/auth/cas?ticket=ST-AUTO", nil
	}
	if err := sess.loginAuthCas(srv.URL+"/login", "Shanghaitech.edu.cn", "", provider); err != nil {
		t.Fatalf("loginAuthCas with provider error = %v", err)
	}
	if !called || !hitCAS {
		t.Fatalf("expected provider and CAS endpoint to be called (called=%v hitCAS=%v)", called, hitCAS)
	}

	badProvider := func(string) (string, error) {
		return "https://evil.example/passport/v1/auth/cas?ticket=ST-BAD", nil
	}
	if err := sess.loginAuthCas(srv.URL+"/login", "Shanghaitech.edu.cn", "", badProvider); err == nil {
		t.Fatal("expected invalid host from provider to be rejected")
	}
}
