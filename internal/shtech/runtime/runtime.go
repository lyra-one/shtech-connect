package runtime

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"os"
	"time"

	atrustclient "github.com/mythologyli/zju-connect/client/atrust"
	"github.com/mythologyli/zju-connect/internal/shtech/clash"
	"github.com/mythologyli/zju-connect/internal/shtech/config"
	"github.com/mythologyli/zju-connect/internal/shtech/probe"
	"github.com/mythologyli/zju-connect/internal/shtech/sysproxy"
)

type Info struct {
	PID         int                             `json:"pid"`
	Executable  string                          `json:"executable"`
	Version     string                          `json:"version"`
	ControlAddr string                          `json:"control_addr"`
	Token       string                          `json:"token"`
	StartedAt   time.Time                       `json:"started_at"`
	State       string                          `json:"state"`
	ProxyMode   config.ProxyMode                `json:"proxy_mode"`
	HTTPBind    string                          `json:"http_bind"`
	SocksBind   string                          `json:"socks_bind"`
	PACURL      string                          `json:"pac_url,omitempty"`
	GatewayDNS  string                          `json:"gateway_dns"`
	VirtualIP   string                          `json:"virtual_ip,omitempty"`
	LastError   string                          `json:"last_error,omitempty"`
	LastErrorAt time.Time                       `json:"last_error_at,omitempty"`
	LastProbe   *probe.DualResult               `json:"last_probe,omitempty"`
	LastProbeAt time.Time                       `json:"last_probe_at,omitempty"`
	Nodes       *atrustclient.NodeStatusSnapshot `json:"nodes,omitempty"`
	SystemProxy *sysproxy.State                 `json:"system_proxy,omitempty"`
	Clash       *clash.Status                   `json:"clash,omitempty"`
}

func randomToken() string {
	var b [16]byte
	_, _ = rand.Read(b[:])
	return hex.EncodeToString(b[:])
}

func WriteInfo(path string, info Info) error {
	raw, err := json.MarshalIndent(info, "", "  ")
	if err != nil {
		return err
	}
	return config.WriteFileAtomic(path, raw, 0o600)
}

func ReadInfo(path string) (Info, error) {
	raw, err := os.ReadFile(path)
	if err != nil {
		return Info{}, err
	}
	var info Info
	if err := json.Unmarshal(raw, &info); err != nil {
		return Info{}, err
	}
	return info, nil
}

type Server struct {
	addr     string
	token    string
	listener net.Listener
	httpSrv  *http.Server
}

func StartServer(getStatus func() Info, onShutdown func()) (*Server, error) {
	return StartServerWithRecover(getStatus, onShutdown, nil)
}

func StartServerWithRecover(getStatus func() Info, onShutdown func(), onRecover func()) (*Server, error) {
	ln, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		return nil, err
	}
	token := randomToken()
	mux := http.NewServeMux()
	authOK := func(r *http.Request) bool {
		return r.Header.Get("X-Shtech-Token") == token
	}
	mux.HandleFunc("/status", func(w http.ResponseWriter, r *http.Request) {
		if !authOK(r) {
			http.Error(w, "unauthorized", http.StatusUnauthorized)
			return
		}
		info := getStatus()
		info.Token = "" // Never echo control token back over HTTP.
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(info)
	})
	mux.HandleFunc("/shutdown", func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost || !authOK(r) {
			http.Error(w, "unauthorized", http.StatusUnauthorized)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"ok":true}`))
		go onShutdown()
	})
	mux.HandleFunc("/recover", func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost || !authOK(r) {
			http.Error(w, "unauthorized", http.StatusUnauthorized)
			return
		}
		if onRecover == nil {
			http.Error(w, "recover unsupported", http.StatusNotImplemented)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"ok":true}`))
		go onRecover()
	})
	srv := &http.Server{Handler: mux, ReadHeaderTimeout: 3 * time.Second}
	go func() {
		_ = srv.Serve(ln)
	}()
	return &Server{addr: ln.Addr().String(), token: token, listener: ln, httpSrv: srv}, nil
}

func (s *Server) Addr() string  { return s.addr }
func (s *Server) Token() string { return s.token }

func (s *Server) Close() {
	if s == nil {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	_ = s.httpSrv.Shutdown(ctx)
}

func QueryStatus(info Info) (Info, error) {
	req, err := http.NewRequest(http.MethodGet, "http://"+info.ControlAddr+"/status", nil)
	if err != nil {
		return Info{}, err
	}
	req.Header.Set("X-Shtech-Token", info.Token)
	client := &http.Client{Timeout: 3 * time.Second}
	resp, err := client.Do(req)
	if err != nil {
		return Info{}, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return Info{}, fmt.Errorf("control status HTTP %d", resp.StatusCode)
	}
	var out Info
	if err := json.NewDecoder(resp.Body).Decode(&out); err != nil {
		return Info{}, err
	}
	return out, nil
}

func RequestShutdown(info Info) error {
	req, err := http.NewRequest(http.MethodPost, "http://"+info.ControlAddr+"/shutdown", nil)
	if err != nil {
		return err
	}
	req.Header.Set("X-Shtech-Token", info.Token)
	client := &http.Client{Timeout: 5 * time.Second}
	resp, err := client.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("control shutdown HTTP %d", resp.StatusCode)
	}
	return nil
}

func RequestRecover(info Info) error {
	req, err := http.NewRequest(http.MethodPost, "http://"+info.ControlAddr+"/recover", nil)
	if err != nil {
		return err
	}
	req.Header.Set("X-Shtech-Token", info.Token)
	client := &http.Client{Timeout: 5 * time.Second}
	resp, err := client.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("control recover HTTP %d", resp.StatusCode)
	}
	return nil
}
