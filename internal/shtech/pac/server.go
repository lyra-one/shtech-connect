package pac

import (
	"context"
	"encoding/json"
	"net"
	"net/http"
	"sync"
	"time"
)

// Server hosts /proxy.pac and /pac/rules.json strictly on loopback.
type Server struct {
	addr     string
	listener net.Listener
	httpSrv  *http.Server
	fellBack bool

	mu      sync.RWMutex
	ruleSet RuleSet
	script  []byte
}

// StartServer listens on bindAddr (falling back to 127.0.0.1:0 if occupied).
func StartServer(bindAddr string, initial RuleSet) (*Server, error) {
	if bindAddr == "" {
		bindAddr = "127.0.0.1:11082"
	}
	fellBack := false
	ln, err := net.Listen("tcp4", bindAddr)
	if err != nil {
		ln, err = net.Listen("tcp4", "127.0.0.1:0")
		if err != nil {
			return nil, err
		}
		fellBack = true
	}
	s := &Server{
		addr:     ln.Addr().String(),
		listener: ln,
		fellBack: fellBack,
	}
	s.Update(initial)

	mux := http.NewServeMux()
	mux.HandleFunc("/proxy.pac", func(w http.ResponseWriter, r *http.Request) {
		s.mu.RLock()
		body := s.script
		s.mu.RUnlock()
		w.Header().Set("Content-Type", "application/x-ns-proxy-autoconfig; charset=utf-8")
		w.Header().Set("Cache-Control", "no-store")
		_, _ = w.Write(body)
	})
	mux.HandleFunc("/pac/rules.json", func(w http.ResponseWriter, r *http.Request) {
		s.mu.RLock()
		rs := s.ruleSet
		s.mu.RUnlock()
		w.Header().Set("Content-Type", "application/json; charset=utf-8")
		w.Header().Set("Cache-Control", "no-store")
		enc := json.NewEncoder(w)
		enc.SetIndent("", "  ")
		_ = enc.Encode(rs)
	})

	s.httpSrv = &http.Server{Handler: mux, ReadHeaderTimeout: 3 * time.Second}
	go func() {
		_ = s.httpSrv.Serve(ln)
	}()
	return s, nil
}

// Update atomically swaps the served PAC script and JSON rules snapshot.
func (s *Server) Update(rs RuleSet) {
	script := []byte(RenderPAC(rs))
	s.mu.Lock()
	s.ruleSet = rs
	s.script = script
	s.mu.Unlock()
}

func (s *Server) Addr() string   { return s.addr }
func (s *Server) URL() string    { return "http://" + s.addr + "/proxy.pac" }
func (s *Server) FellBack() bool { return s.fellBack }

func (s *Server) RuleSet() RuleSet {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.ruleSet
}

func (s *Server) Close() {
	if s == nil {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	_ = s.httpSrv.Shutdown(ctx)
}
