package dnsfallback

import (
	"context"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"strings"
	"sync"
	"time"
)

// Server is an embedded ephemeral loopback UDP DNS server that eliminates the
// external gateway_dns_probe.py script and fixed port 15353.
type Server struct {
	host       string
	fallbackIP net.IP
	conn       *net.UDPConn
	addr       string
	stopOnce   sync.Once
	done       chan struct{}
	mu         sync.RWMutex
	cachedIP   net.IP
	cachedAt   time.Time
	onLog      func(level, msg string)
	dohURL     string
	httpClient *http.Client
}

const defaultDoHURL = "https://dns.alidns.com/resolve"

func isUsableGatewayIP(ip net.IP) bool {
	ip4 := ip.To4()
	if ip4 == nil {
		return false
	}
	if ip4.IsLoopback() || ip4.IsUnspecified() || ip4.IsMulticast() {
		return false
	}
	// Reject Clash/TUN Fake-IP benchmark range (198.18.0.0/15).
	if ip4[0] == 198 && (ip4[1] == 18 || ip4[1] == 19) {
		return false
	}
	return true
}

func Start(host, fallbackIP string, onLog func(level, msg string)) (*Server, error) {
	ip := net.ParseIP(fallbackIP).To4()
	if ip == nil {
		return nil, fmt.Errorf("invalid fallback gateway IP: %q", fallbackIP)
	}
	pc, err := net.ListenUDP("udp4", &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1), Port: 0})
	if err != nil {
		return nil, fmt.Errorf("bind embedded DNS helper: %w", err)
	}
	s := &Server{
		host:       strings.ToLower(strings.TrimSuffix(host, ".")),
		fallbackIP: ip,
		conn:       pc,
		addr:       pc.LocalAddr().String(),
		done:       make(chan struct{}),
		onLog:      onLog,
	}
	go s.serve()
	return s, nil
}

func (s *Server) Addr() string {
	return s.addr
}

func (s *Server) Close() error {
	var err error
	s.stopOnce.Do(func() {
		close(s.done)
		err = s.conn.Close()
	})
	return err
}

func (s *Server) log(level, msg string) {
	if s.onLog != nil {
		s.onLog(level, msg)
	}
}

func (s *Server) resolveTarget() net.IP {
	s.mu.RLock()
	if s.cachedIP != nil && time.Since(s.cachedAt) < 10*time.Minute {
		ip := append(net.IP(nil), s.cachedIP...)
		s.mu.RUnlock()
		return ip
	}
	s.mu.RUnlock()

	if ip, err := lookupDoHWithClient(s.httpClient, s.dohURL, s.host); err == nil {
		s.mu.Lock()
		s.cachedIP = ip
		s.cachedAt = time.Now()
		s.mu.Unlock()
		s.log("info", fmt.Sprintf("resolved gateway %s -> %s via DoH", s.host, ip.String()))
		return ip
	} else {
		s.log("warn", fmt.Sprintf("DoH lookup for %s failed (%v); using verified fallback %s", s.host, err, s.fallbackIP.String()))
	}
	return s.fallbackIP
}

func lookupDoHWithClient(client *http.Client, baseURL, host string) (net.IP, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	if baseURL == "" {
		baseURL = defaultDoHURL
	}
	if client == nil {
		transport := http.DefaultTransport.(*http.Transport).Clone()
		transport.Proxy = nil
		client = &http.Client{Transport: transport, Timeout: 3 * time.Second}
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, baseURL+"?name="+host+"&type=1", nil)
	if err != nil {
		return nil, err
	}
	resp, err := client.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("DoH HTTP %d", resp.StatusCode)
	}
	var body struct {
		Answer []struct {
			Type int    `json:"type"`
			Data string `json:"data"`
		} `json:"Answer"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&body); err != nil {
		return nil, err
	}
	for _, ans := range body.Answer {
		if ans.Type == 1 {
			if ip := net.ParseIP(ans.Data).To4(); ip != nil && isUsableGatewayIP(ip) {
				return ip, nil
			}
		}
	}
	return nil, fmt.Errorf("no usable A record returned")
}

func (s *Server) serve() {
	buf := make([]byte, 4096)
	for {
		n, peer, err := s.conn.ReadFromUDP(buf)
		if err != nil {
			select {
			case <-s.done:
				return
			default:
				continue
			}
		}
		resp := BuildResponse(buf[:n], s.host, s.resolveTarget)
		if resp != nil {
			_, _ = s.conn.WriteToUDP(resp, peer)
		}
	}
}

func BuildResponse(packet []byte, targetHost string, resolveIP func() net.IP) []byte {
	if len(packet) < 12 || binary.BigEndian.Uint16(packet[4:6]) != 1 {
		return nil
	}
	pos := 12
	var labels []string
	for {
		if pos >= len(packet) {
			return nil
		}
		size := int(packet[pos])
		if size == 0 {
			pos++
			break
		}
		if size > 63 || pos+1+size > len(packet) {
			return nil
		}
		labels = append(labels, string(packet[pos+1:pos+1+size]))
		pos += 1 + size
	}
	if pos+4 > len(packet) {
		return nil
	}
	qtype := binary.BigEndian.Uint16(packet[pos : pos+2])
	qclass := binary.BigEndian.Uint16(packet[pos+2 : pos+4])
	end := pos + 4
	name := strings.ToLower(strings.Join(labels, "."))

	status := uint16(0x8183) // NXDOMAIN
	var answer []byte
	if name == strings.ToLower(targetHost) {
		status = 0x8180
		if qtype == 1 && qclass == 1 {
			if ip := resolveIP().To4(); ip != nil {
				answer = make([]byte, 16)
				binary.BigEndian.PutUint16(answer[0:2], 0xC00C)
				binary.BigEndian.PutUint16(answer[2:4], 1)
				binary.BigEndian.PutUint16(answer[4:6], 1)
				binary.BigEndian.PutUint32(answer[6:10], 60)
				binary.BigEndian.PutUint16(answer[10:12], 4)
				copy(answer[12:16], ip)
			}
		}
	}

	out := make([]byte, 0, end+len(answer))
	out = append(out, packet[0], packet[1])
	header := make([]byte, 10)
	binary.BigEndian.PutUint16(header[0:2], status)
	binary.BigEndian.PutUint16(header[2:4], 1)
	if len(answer) > 0 {
		binary.BigEndian.PutUint16(header[4:6], 1)
	}
	out = append(out, header...)
	out = append(out, packet[12:end]...)
	out = append(out, answer...)
	return out
}
