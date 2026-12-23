package probe

import (
	"fmt"
	"net"
	"testing"
	"time"
)

func startFakeHTTPProxy(t *testing.T, status int, body string) string {
	t.Helper()
	ln, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = ln.Close() })
	go func() {
		conn, err := ln.Accept()
		if err != nil {
			return
		}
		defer conn.Close()
		buf := make([]byte, 1024)
		_, _ = conn.Read(buf)
		_, _ = fmt.Fprintf(conn, "HTTP/1.1 %d Status\r\nContent-Length: %d\r\n\r\n%s", status, len(body), body)
	}()
	return ln.Addr().String()
}

func startFakeSOCKS5Proxy(t *testing.T, reply byte) string {
	t.Helper()
	ln, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = ln.Close() })
	go func() {
		conn, err := ln.Accept()
		if err != nil {
			return
		}
		defer conn.Close()
		buf := make([]byte, 64)
		_, _ = conn.Read(buf[:3])
		_, _ = conn.Write([]byte{0x05, 0x00})
		_, _ = conn.Read(buf[:10])
		_, _ = conn.Write([]byte{0x05, reply, 0x00, 0x01, 0, 0, 0, 0, 0, 0})
	}()
	return ln.Addr().String()
}

func TestProbeHTTPAndSOCKS5(t *testing.T) {
	if r := ProbeHTTP(startFakeHTTPProxy(t, 200, ""), "10.19.29.162:22", time.Second); !r.OK || r.Code != CodeOK {
		t.Fatalf("expected OK, got %+v", r)
	}
	if r := ProbeHTTP(startFakeHTTPProxy(t, 500, "invalid SID"), "10.19.29.162:22", time.Second); r.Code != CodeAuthExpired {
		t.Fatalf("expected AUTH_EXPIRED, got %+v", r)
	}
	if r := ProbeHTTP(startFakeHTTPProxy(t, 500, "no available aTrust node"), "10.19.29.162:22", time.Second); r.Code != CodeNoNode {
		t.Fatalf("expected NO_NODE, got %+v", r)
	}
	if r := ProbeHTTP(startFakeHTTPProxy(t, 500, "connect: network is unreachable"), "10.19.29.162:22", time.Second); r.Code != CodeNetworkDown {
		t.Fatalf("expected NETWORK_DOWN, got %+v", r)
	}
	if r := ProbeSOCKS5(startFakeSOCKS5Proxy(t, 0x00), "10.19.29.162:22", time.Second); !r.OK {
		t.Fatalf("expected SOCKS5 OK, got %+v", r)
	}
	if r := ProbeSOCKS5(startFakeSOCKS5Proxy(t, 0x03), "10.19.29.162:22", time.Second); r.Code != CodeNetworkDown {
		t.Fatalf("expected SOCKS5 NETWORK_DOWN, got %+v", r)
	}
	if r := ProbeSOCKS5(startFakeSOCKS5Proxy(t, 0x08), "10.19.29.162:22", time.Second); r.Code != CodeNoNode {
		t.Fatalf("expected SOCKS5 NO_NODE, got %+v", r)
	}
}

func TestProbeBothRequiresBothChannels(t *testing.T) {
	h := startFakeHTTPProxy(t, 200, "")
	s := startFakeSOCKS5Proxy(t, 0x08)
	res := ProbeBoth(h, s, "10.19.29.162:22", time.Second)
	if res.OK || res.Code != CodeNoNode {
		t.Fatalf("expected overall NO_NODE when SOCKS5 fails, got %+v", res)
	}
}
