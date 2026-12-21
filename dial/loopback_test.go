package dial

import (
	"context"
	"errors"
	"testing"
)

func TestGatewayLoopbackCircuitBreaker(t *testing.T) {
	d := NewDialer(nil, nil, nil, false, "")
	d.SetBlockedAddrs([]string{
		"119.78.254.241:441",
		"59.78.171.241:441",
		"[2001:da8:801d:d5a:9020:100:d:5a93]:441",
		"bad-entry",
	})

	for _, addr := range []string{
		"119.78.254.241:441",
		"59.78.171.241:441",
		"[2001:da8:801d:d5a:9020:100:d:5a93]:441",
		"[2001:DA8:801D:0D5A:9020:0100:000D:5A93]:441",
	} {
		if _, err := d.Dial(context.Background(), "tcp", addr); !errors.Is(err, ErrGatewayLoopback) {
			t.Fatalf("Dial(%q) err = %v, want ErrGatewayLoopback", addr, err)
		}
		if _, err := d.DialIPPort(context.Background(), "tcp", addr); !errors.Is(err, ErrGatewayLoopback) {
			t.Fatalf("DialIPPort(%q) err = %v, want ErrGatewayLoopback", addr, err)
		}
	}

	if d.isBlockedAddr("119.78.254.241:443") {
		t.Fatal("different port on gateway IP should not be blocked")
	}
	if d.isBlockedAddr("10.15.44.192:443") {
		t.Fatal("regular campus resource should not be blocked")
	}
}
