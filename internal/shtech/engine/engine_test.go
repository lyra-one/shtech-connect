package engine

import (
	"encoding/json"
	"log/slog"
	"testing"

	"github.com/mythologyli/zju-connect/client/atrust/auth"
)

func TestStateLevelSeverity(t *testing.T) {
	if got := stateLevel(StateFailed); got != slog.LevelError {
		t.Fatalf("StateFailed level = %v, want Error", got)
	}
	if got := stateLevel(StateDegraded); got != slog.LevelWarn {
		t.Fatalf("StateDegraded level = %v, want Warn", got)
	}
	if got := stateLevel(StateHealthy); got != slog.LevelInfo {
		t.Fatalf("StateHealthy level = %v, want Info", got)
	}
}

func TestPreserveDeviceDataKeepsDeviceIDAndDropsCookies(t *testing.T) {
	raw := []byte(`{"cookies":[{"host":"vpn.shanghaitech.edu.cn","scheme":"https","name":"sid","value":"secret"}],"device_id":"dev-123","server_version_info":{"code":0}}`)
	out := preserveDeviceData(raw)
	if len(out) == 0 {
		t.Fatal("expected preserved device data")
	}
	var got auth.ClientAuthData
	if err := json.Unmarshal(out, &got); err != nil {
		t.Fatalf("unmarshal preserved data: %v", err)
	}
	if got.DeviceID != "dev-123" {
		t.Fatalf("device_id = %q, want dev-123", got.DeviceID)
	}
	if len(got.Cookies) != 0 {
		t.Fatalf("expected expired cookies to be dropped, got %+v", got.Cookies)
	}
	if string(got.ServerVersionInfo) != `{"code":0}` {
		t.Fatalf("server_version_info = %s, want {\"code\":0}", got.ServerVersionInfo)
	}
	if preserveDeviceData([]byte(`{"cookies":[]}`)) != nil {
		t.Fatal("missing device_id should return nil")
	}
	if preserveDeviceData([]byte(`not-json`)) != nil {
		t.Fatal("invalid JSON should return nil")
	}
}
