package dnsfallback

import (
	"bytes"
	"net"
	"testing"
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
