package auth

import (
	"encoding/json"
	"testing"
)

func TestQueryDeviceResultIsTrusted(t *testing.T) {
	var shanghaiUntrusted QueryDeviceResult
	if err := json.Unmarshal([]byte(`{"selfId":"self","deviceTrusted":false,"currentTrustStatus":0,"currentTrustDeviceCount":2,"maxDeviceCount":3,"trustDeviceConfig":{"enable":true,"enableSelfBind":1,"pcLimit":3,"mobileLimit":3},"data":[{"id":"other","deviceType":"SDPClient","os":"Mac","osVersion":"26.5.2","onlineStatus":false}]}`), &shanghaiUntrusted); err != nil {
		t.Fatalf("unmarshal untrusted: %v", err)
	}
	if shanghaiUntrusted.IsTrusted() {
		t.Fatal("expected currentTrustStatus=0 to be untrusted")
	}

	var shanghaiTrusted QueryDeviceResult
	if err := json.Unmarshal([]byte(`{"selfId":"self","deviceTrusted":false,"currentTrustStatus":1}`), &shanghaiTrusted); err != nil {
		t.Fatalf("unmarshal trusted: %v", err)
	}
	if !shanghaiTrusted.IsTrusted() {
		t.Fatal("expected currentTrustStatus=1 to be trusted")
	}

	var byMembership QueryDeviceResult
	if err := json.Unmarshal([]byte(`{"selfId":"self","deviceTrusted":false,"currentTrustStatus":0,"data":[{"id":"self"}]}`), &byMembership); err != nil {
		t.Fatalf("unmarshal membership: %v", err)
	}
	if !byMembership.IsTrusted() {
		t.Fatal("expected selfId membership in data[] to be trusted")
	}

	var upstream QueryDeviceResult
	if err := json.Unmarshal([]byte(`{"selfId":"self","deviceTrusted":true}`), &upstream); err != nil {
		t.Fatalf("unmarshal upstream: %v", err)
	}
	if !upstream.IsTrusted() {
		t.Fatal("expected deviceTrusted=true to be trusted")
	}
}
