package resolve

import (
	"errors"
	"net"
	"strings"
	"testing"
)

func TestRewriteDNSErrorReplacesMisleadingSystemDNS(t *testing.T) {
	err := errors.New("lookup mail.shanghaitech.edu.cn on [fd7a:115c:a1e0::53]:53: i/o timeout")
	got := RewriteDNSError(err, "10.15.44.11")
	if strings.Contains(got, "fd7a:115c:a1e0::53") {
		t.Fatalf("misleading system DNS leaked: %q", got)
	}
	want := "lookup mail.shanghaitech.edu.cn via vpn-dns 10.15.44.11:53: i/o timeout"
	if got != want {
		t.Fatalf("RewriteDNSError() = %q, want %q", got, want)
	}
	if RewriteDNSError(nil, "10.15.44.11") != "" {
		t.Fatal("nil error should format to empty string")
	}
	raw := errors.New("custom timeout")
	if RewriteDNSError(raw, "10.15.44.11") != "custom timeout" {
		t.Fatal("error without ' on <addr>: ' should stay unchanged")
	}
}

func TestIsFakeIP(t *testing.T) {
	for _, ip := range []string{"198.18.0.1", "198.18.12.34", "198.19.255.254"} {
		if !isFakeIP(net.ParseIP(ip)) {
			t.Fatalf("expected %s to be detected as Fake-IP", ip)
		}
	}
	for _, ip := range []string{"10.15.44.11", "59.78.171.240", "223.5.5.5", "198.17.255.255", "198.20.0.1", "2001:da8::1"} {
		if isFakeIP(net.ParseIP(ip)) {
			t.Fatalf("did not expect %s to be detected as Fake-IP", ip)
		}
	}
	if isFakeIP(nil) {
		t.Fatal("nil IP should not be Fake-IP")
	}
}
