package probe

import (
	"bufio"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"strconv"
	"strings"
	"time"
)

type Code string

const (
	CodeOK          Code = "OK"
	CodeAuthExpired Code = "AUTH_EXPIRED"
	CodeNoNode      Code = "NO_NODE"
	CodeNodeReset   Code = "NODE_RESET"
	CodeNetworkDown Code = "NETWORK_DOWN"
	CodeProxyDown   Code = "PROXY_DOWN"
	CodeTimeout     Code = "TIMEOUT"
	CodeUnknown     Code = "UNKNOWN"
)

type ChannelResult struct {
	Channel   string `json:"channel"`
	Code      Code   `json:"code"`
	OK        bool   `json:"ok"`
	LatencyMS int64  `json:"latency_ms"`
	Message   string `json:"message"`
	RawStatus int    `json:"raw_status,omitempty"`
}

type DualResult struct {
	OK     bool          `json:"ok"`
	Code   Code          `json:"code"`
	HTTP   ChannelResult `json:"http"`
	SOCKS5 ChannelResult `json:"socks5"`
}

func ProbeHTTP(proxyAddr, target string, timeout time.Duration) ChannelResult {
	start := time.Now()
	conn, err := net.DialTimeout("tcp", proxyAddr, timeout)
	if err != nil {
		code := CodeProxyDown
		var nerr net.Error
		if errors.As(err, &nerr) && nerr.Timeout() {
			code = CodeTimeout
		}
		return ChannelResult{Channel: "http", Code: code, LatencyMS: time.Since(start).Milliseconds(), Message: err.Error()}
	}
	defer conn.Close()
	_ = conn.SetDeadline(time.Now().Add(timeout))

	req := fmt.Sprintf("CONNECT %s HTTP/1.1\r\nHost: %s\r\n\r\n", target, target)
	if _, err := conn.Write([]byte(req)); err != nil {
		return ChannelResult{Channel: "http", Code: CodeUnknown, LatencyMS: time.Since(start).Milliseconds(), Message: err.Error()}
	}
	resp, err := http.ReadResponse(bufio.NewReader(conn), &http.Request{Method: http.MethodConnect})
	if err != nil {
		code := CodeUnknown
		var nerr net.Error
		if errors.As(err, &nerr) && nerr.Timeout() {
			code = CodeTimeout
		} else if strings.Contains(strings.ToLower(err.Error()), "reset") {
			code = CodeNodeReset
		}
		return ChannelResult{Channel: "http", Code: code, LatencyMS: time.Since(start).Milliseconds(), Message: err.Error()}
	}
	defer resp.Body.Close()
	lat := time.Since(start).Milliseconds()
	if resp.StatusCode == http.StatusOK {
		return ChannelResult{Channel: "http", Code: CodeOK, OK: true, LatencyMS: lat, RawStatus: 200, Message: "HTTP CONNECT tunnel OK"}
	}
	body, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
	lower := strings.ToLower(string(body))
	code := CodeUnknown
	msg := fmt.Sprintf("HTTP %d", resp.StatusCode)
	switch {
	case strings.Contains(lower, "invalid sid"):
		code = CodeAuthExpired
		msg = "invalid SID (session expired)"
	case strings.Contains(lower, "no available atrust node"):
		code = CodeNoNode
		msg = "no available aTrust node"
	case strings.Contains(lower, "network is unreachable") || strings.Contains(lower, "no route to host") || strings.Contains(lower, "network unreachable"):
		code = CodeNetworkDown
		msg = "network unreachable"
	case strings.Contains(lower, "connection reset"):
		code = CodeNodeReset
		msg = "aTrust node connection reset"
	}
	return ChannelResult{Channel: "http", Code: code, LatencyMS: lat, RawStatus: resp.StatusCode, Message: msg}
}

func ProbeSOCKS5(proxyAddr, target string, timeout time.Duration) ChannelResult {
	start := time.Now()
	host, portText, err := net.SplitHostPort(target)
	if err != nil {
		return ChannelResult{Channel: "socks5", Code: CodeUnknown, Message: err.Error()}
	}
	port, err := strconv.Atoi(portText)
	if err != nil {
		return ChannelResult{Channel: "socks5", Code: CodeUnknown, Message: err.Error()}
	}
	ip := net.ParseIP(host).To4()
	if ip == nil {
		return ChannelResult{Channel: "socks5", Code: CodeUnknown, Message: "probe target must be IPv4"}
	}

	conn, err := net.DialTimeout("tcp", proxyAddr, timeout)
	if err != nil {
		code := CodeProxyDown
		var nerr net.Error
		if errors.As(err, &nerr) && nerr.Timeout() {
			code = CodeTimeout
		}
		return ChannelResult{Channel: "socks5", Code: code, LatencyMS: time.Since(start).Milliseconds(), Message: err.Error()}
	}
	defer conn.Close()
	_ = conn.SetDeadline(time.Now().Add(timeout))

	if _, err := conn.Write([]byte{0x05, 0x01, 0x00}); err != nil {
		return ChannelResult{Channel: "socks5", Code: CodeUnknown, LatencyMS: time.Since(start).Milliseconds(), Message: err.Error()}
	}
	authResp := make([]byte, 2)
	if _, err := io.ReadFull(conn, authResp); err != nil {
		return ChannelResult{Channel: "socks5", Code: CodeUnknown, LatencyMS: time.Since(start).Milliseconds(), Message: err.Error()}
	}
	if authResp[0] != 0x05 || authResp[1] != 0x00 {
		return ChannelResult{Channel: "socks5", Code: CodeProxyDown, LatencyMS: time.Since(start).Milliseconds(), Message: "SOCKS5 rejected no-auth"}
	}

	req := make([]byte, 10)
	req[0], req[1], req[2], req[3] = 0x05, 0x01, 0x00, 0x01
	copy(req[4:8], ip)
	binary.BigEndian.PutUint16(req[8:10], uint16(port))
	if _, err := conn.Write(req); err != nil {
		return ChannelResult{Channel: "socks5", Code: CodeUnknown, LatencyMS: time.Since(start).Milliseconds(), Message: err.Error()}
	}
	reply := make([]byte, 10)
	if _, err := io.ReadFull(conn, reply[:2]); err != nil {
		code := CodeUnknown
		var nerr net.Error
		if errors.As(err, &nerr) && nerr.Timeout() {
			code = CodeTimeout
		}
		return ChannelResult{Channel: "socks5", Code: code, LatencyMS: time.Since(start).Milliseconds(), Message: err.Error()}
	}
	// Drain the rest of the SOCKS5 reply header so closing does not trigger a TCP RST.
	if _, err := io.ReadFull(conn, reply[2:4]); err == nil {
		switch reply[3] {
		case 0x01: // IPv4 + port
			_, _ = io.ReadFull(conn, make([]byte, 6))
		case 0x04: // IPv6 + port
			_, _ = io.ReadFull(conn, make([]byte, 18))
		case 0x03: // domain
			lbuf := make([]byte, 1)
			if _, err := io.ReadFull(conn, lbuf); err == nil {
				_, _ = io.ReadFull(conn, make([]byte, int(lbuf[0])+2))
			}
		}
	}
	if tc, ok := conn.(*net.TCPConn); ok {
		_ = tc.CloseWrite()
	}
	lat := time.Since(start).Milliseconds()
	if reply[1] == 0x00 {
		return ChannelResult{Channel: "socks5", Code: CodeOK, OK: true, LatencyMS: lat, Message: "SOCKS5 tunnel OK"}
	}
	reason := map[byte]string{
		0x01: "general failure",
		0x02: "not allowed",
		0x03: "network unreachable",
		0x04: "host unreachable",
		0x05: "connection refused",
		0x08: "VPN node rejected tunnel",
	}[reply[1]]
	if reason == "" {
		reason = fmt.Sprintf("reply code %d", reply[1])
	}
	code := CodeUnknown
	switch reply[1] {
	case 0x03, 0x04:
		code = CodeNetworkDown
	case 0x08:
		code = CodeNoNode
	}
	return ChannelResult{Channel: "socks5", Code: code, LatencyMS: lat, RawStatus: int(reply[1]), Message: reason}
}

func ProbeBoth(httpAddr, socksAddr, target string, timeout time.Duration) DualResult {
	h := ProbeHTTP(httpAddr, target, timeout)
	s := ProbeSOCKS5(socksAddr, target, timeout)
	overall := CodeOK
	switch {
	case h.Code == CodeAuthExpired:
		overall = CodeAuthExpired
	case !h.OK:
		overall = h.Code
	case !s.OK:
		overall = s.Code
	}
	return DualResult{
		OK:     h.OK && s.OK,
		Code:   overall,
		HTTP:   h,
		SOCKS5: s,
	}
}
