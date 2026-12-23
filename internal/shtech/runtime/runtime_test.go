package runtime

import (
	"testing"
	"time"
)

func TestStartServerRecoverAuthAndDispatch(t *testing.T) {
	recovered := make(chan struct{}, 1)
	srv, err := StartServerWithRecover(
		func() Info { return Info{State: "DEGRADED"} },
		func() {},
		func() { recovered <- struct{}{} },
	)
	if err != nil {
		t.Fatal(err)
	}
	defer srv.Close()

	// Wrong token must fail.
	if err := RequestRecover(Info{ControlAddr: srv.Addr(), Token: "bad"}); err == nil {
		t.Fatal("expected unauthorized error for wrong token")
	}

	// Valid token dispatches callback.
	if err := RequestRecover(Info{ControlAddr: srv.Addr(), Token: srv.Token()}); err != nil {
		t.Fatalf("RequestRecover failed: %v", err)
	}
	select {
	case <-recovered:
	case <-time.After(time.Second):
		t.Fatal("timed out waiting for recover callback")
	}
}
