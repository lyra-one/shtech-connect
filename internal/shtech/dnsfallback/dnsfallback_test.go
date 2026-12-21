package dnsfallback

import (
	"bytes"
	"net"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

func TestBuildResponseAnswersTargetAndNXDOMAINOtherwise(t *testing.T) {
	vpnQ := []byte{
		0x12, 0x34, 0x01, 0x00, 0x00, 0x01, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00,
		3, 'v', 'p', 'n', 12, 's', 'h', 'a', 'n', 'g', 'h', 'a', 'i', 't', 'e', 'c', 'h', 3, 'e', 'd', 'u', 2, 'c', 'n', 0,
		0x00, 0x01, 0x00, 0x01,
	}
	resp := BuildResponse(vpnQ, "vpn.shanghaitech.edu.cn", func() net.IP { return net.IPv4(59, 78, 171, 240) })
	if resp == nil || resp[0] != 0x12 || resp[1] != 0x34 || resp[7] != 1 {
		t.Fatalf("unexpected VPN DNS response: %x", resp)
	}
	if !bytes.HasSuffix(resp, []byte{59, 78, 171, 240}) {
		t.Fatalf("expected 59.78.171.240 suffix, got %x", resp)
	}

	otherQ := []byte{
		0xab, 0xcd, 0x01, 0x00, 0x00, 0x01, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00,
		7, 'e', 'x', 'a', 'm', 'p', 'l', 'e', 3, 'c', 'o', 'm', 0,
		0x00, 0x01, 0x00, 0x01,
	}
	otherResp := BuildResponse(otherQ, "vpn.shanghaitech.edu.cn", func() net.IP { return net.IPv4(59, 78, 171, 240) })
	if otherResp == nil || otherResp[2] != 0x81 || otherResp[3] != 0x83 || otherResp[7] != 0 {
		t.Fatalf("expected NXDOMAIN, got %x", otherResp)
	}
}

func TestDoHFallbackFiltersBadAnswersAndTimeouts(t *testing.T) {
	fallback := net.IPv4(59, 78, 171, 240)
	cases := []struct {
		name    string
		handler http.HandlerFunc
		timeout time.Duration
		wantIP  net.IP
	}{
		{
			name: "timeout",
			handler: func(w http.ResponseWriter, r *http.Request) {
				time.Sleep(150 * time.Millisecond)
			},
			timeout: 30 * time.Millisecond,
			wantIP:  fallback,
		},
		{
			name: "fake-ip-198-18",
			handler: func(w http.ResponseWriter, r *http.Request) {
				_, _ = w.Write([]byte(`{"Answer":[{"type":1,"data":"198.18.0.12"}]}`))
			},
			timeout: time.Second,
			wantIP:  fallback,
		},
		{
			name: "fake-ip-198-19",
			handler: func(w http.ResponseWriter, r *http.Request) {
				_, _ = w.Write([]byte(`{"Answer":[{"type":1,"data":"198.19.1.2"}]}`))
			},
			timeout: time.Second,
			wantIP:  fallback,
		},
		{
			name: "loopback",
			handler: func(w http.ResponseWriter, r *http.Request) {
				_, _ = w.Write([]byte(`{"Answer":[{"type":1,"data":"127.0.0.1"}]}`))
			},
			timeout: time.Second,
			wantIP:  fallback,
		},
		{
			name: "malformed-json",
			handler: func(w http.ResponseWriter, r *http.Request) {
				_, _ = w.Write([]byte(`{broken`))
			},
			timeout: time.Second,
			wantIP:  fallback,
		},
		{
			name: "skips-fake-then-uses-valid",
			handler: func(w http.ResponseWriter, r *http.Request) {
				_, _ = w.Write([]byte(`{"Answer":[{"type":1,"data":"198.18.0.2"},{"type":1,"data":"127.0.0.1"},{"type":1,"data":"119.78.254.240"}]}`))
			},
			timeout: time.Second,
			wantIP:  net.IPv4(119, 78, 254, 240),
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			srv := httptest.NewServer(tc.handler)
			defer srv.Close()
			s := &Server{
				host:       "vpn.shanghaitech.edu.cn",
				fallbackIP: fallback,
				dohURL:     srv.URL,
				httpClient: &http.Client{Timeout: tc.timeout},
			}
			got := s.resolveTarget()
			if !got.Equal(tc.wantIP) {
				t.Fatalf("resolveTarget() = %s, want %s", got, tc.wantIP)
			}
		})
	}
}
