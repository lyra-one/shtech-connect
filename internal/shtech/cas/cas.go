package cas

import (
	"bytes"
	"context"
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math/big"
	"net/http"
	"net/http/cookiejar"
	"net/url"
	"strings"
	"time"

	"golang.org/x/net/html"
)

const (
	BaseURL         = "https://ids.shanghaitech.edu.cn"
	ServiceURL      = "https://vpn.shanghaitech.edu.cn:443/passport/v1/auth/cas?sfDomain=Shanghaitech.edu.cn"
	LoginURL        = BaseURL + "/authserver/login?service=https%3A%2F%2Fvpn.shanghaitech.edu.cn%3A443%2Fpassport%2Fv1%2Fauth%2Fcas%3FsfDomain%3DShanghaitech.edu.cn"
	saltAlphabet    = "ABCDEFGHJKMNPQRSTWXYZabcdefhijkmnprstwxyz2345678"
	defaultUserAgent = "Mozilla/5.0 (Macintosh; Intel Mac OS X 10_15_7) AppleWebKit/537.36 Chrome/131.0.0.0 Safari/537.36"
)

var (
	ErrCaptchaRequired = errors.New("CAPTCHA_REQUIRED")
	ErrFormChanged     = errors.New("CAS_FORM_CHANGED")
	ErrAuthFailed      = errors.New("CAS_AUTH_FAILED")
	ErrInvalidCallback = errors.New("CAS_INVALID_CALLBACK")
)

type FormData struct {
	Fields map[string]string
	Salt   string
}

type Result struct {
	Ticket      string
	CallbackURL string
}

func ParseLoginForm(body []byte) (FormData, error) {
	doc, err := html.Parse(bytes.NewReader(body))
	if err != nil {
		return FormData{}, fmt.Errorf("%w: parse HTML: %v", ErrFormChanged, err)
	}
	form := FormData{Fields: make(map[string]string)}
	var walk func(*html.Node, bool)
	walk = func(n *html.Node, inside bool) {
		if n.Type == html.ElementNode && n.Data == "form" {
			id := attrVal(n, "id")
			inside = id == "pwdFromId"
		}
		if inside && n.Type == html.ElementNode && n.Data == "input" {
			if name := attrVal(n, "name"); name != "" {
				form.Fields[name] = attrVal(n, "value")
			}
			if attrVal(n, "id") == "pwdEncryptSalt" {
				form.Salt = attrVal(n, "value")
			}
		}
		for c := n.FirstChild; c != nil; c = c.NextSibling {
			walk(c, inside)
		}
	}
	walk(doc, false)
	if len(form.Salt) != 16 || form.Fields["cllt"] != "userNameLogin" {
		return FormData{}, fmt.Errorf("%w: missing 16-byte pwdEncryptSalt or cllt=userNameLogin", ErrFormChanged)
	}
	return form, nil
}

func attrVal(n *html.Node, key string) string {
	for _, a := range n.Attr {
		if a.Key == key {
			return a.Val
		}
	}
	return ""
}

func EncryptPassword(plaintext, key, iv []byte) ([]byte, error) {
	if len(key) != 16 || len(iv) != 16 {
		return nil, fmt.Errorf("AES-128-CBC requires 16-byte key and IV")
	}
	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, err
	}
	padLen := aes.BlockSize - (len(plaintext) % aes.BlockSize)
	padded := make([]byte, len(plaintext)+padLen)
	copy(padded, plaintext)
	for i := len(plaintext); i < len(padded); i++ {
		padded[i] = byte(padLen)
	}
	out := make([]byte, len(padded))
	cipher.NewCBCEncrypter(block, iv).CryptBlocks(out, padded)
	return out, nil
}

func randomSaltString(length int) (string, error) {
	out := make([]byte, length)
	max := big.NewInt(int64(len(saltAlphabet)))
	for i := 0; i < length; i++ {
		n, err := rand.Int(rand.Reader, max)
		if err != nil {
			return "", err
		}
		out[i] = saltAlphabet[n.Int64()]
	}
	return string(out), nil
}

func extractErrorTip(body []byte) string {
	doc, err := html.Parse(bytes.NewReader(body))
	if err != nil {
		return ""
	}
	var collectText func(*html.Node, *strings.Builder)
	collectText = func(n *html.Node, b *strings.Builder) {
		if n.Type == html.TextNode {
			b.WriteString(n.Data)
		}
		for c := n.FirstChild; c != nil; c = c.NextSibling {
			collectText(c, b)
		}
	}
	candidates := map[string]int{
		"showErrorTip": 1,
		"errorMsg":     2,
		"msg":          3,
	}
	bestRank := 99
	bestText := ""
	var walk func(*html.Node)
	walk = func(n *html.Node) {
		if n.Type == html.ElementNode {
			if rank, ok := candidates[attrVal(n, "id")]; ok && rank < bestRank {
				var b strings.Builder
				collectText(n, &b)
				text := strings.Join(strings.Fields(b.String()), " ")
				if text != "" {
					runes := []rune(text)
					if len(runes) > 160 {
						text = string(runes[:160]) + "..."
					}
					bestRank = rank
					bestText = text
				}
			}
		}
		for c := n.FirstChild; c != nil; c = c.NextSibling {
			walk(c)
		}
	}
	walk(doc)
	return bestText
}

func NormalizeCallback(location string, expectedHost string) (Result, error) {
	u, err := url.Parse(location)
	if err != nil {
		return Result{}, fmt.Errorf("%w: %v", ErrInvalidCallback, err)
	}
	if expectedHost == "" {
		expectedHost = "vpn.shanghaitech.edu.cn"
	}
	port := u.Port()
	ticket := u.Query().Get("ticket")
	if u.Scheme != "https" || !strings.EqualFold(u.Hostname(), expectedHost) ||
		(port != "" && port != "443") || u.Path != "/passport/v1/auth/cas" ||
		ticket == "" || u.User != nil {
		return Result{}, fmt.Errorf("%w: unexpected Location host=%q path=%q", ErrInvalidCallback, u.Hostname(), u.Path)
	}
	u.Host = expectedHost
	return Result{Ticket: ticket, CallbackURL: u.String()}, nil
}

func Login(ctx context.Context, username, password, expectedVPNHost string) (Result, error) {
	return LoginWithBase(ctx, BaseURL, LoginURL, username, password, expectedVPNHost, nil)
}

func LoginWithBase(ctx context.Context, baseURL, loginURL, username, password, expectedVPNHost string, transport http.RoundTripper) (Result, error) {
	jar, err := cookiejar.New(nil)
	if err != nil {
		return Result{}, err
	}
	if transport == nil {
		base := http.DefaultTransport.(*http.Transport).Clone()
		base.Proxy = nil // Never route CAS login through system proxy to avoid deadlock.
		transport = base
	}
	baseParsed, err := url.Parse(baseURL)
	if err != nil {
		return Result{}, err
	}
	client := &http.Client{
		Jar:       jar,
		Transport: transport,
		Timeout:   25 * time.Second,
		CheckRedirect: func(req *http.Request, via []*http.Request) error {
			if req.URL.Scheme != baseParsed.Scheme || !strings.EqualFold(req.URL.Hostname(), baseParsed.Hostname()) {
				return http.ErrUseLastResponse
			}
			if len(via) >= 10 {
				return errors.New("too many redirects")
			}
			return nil
		},
	}

	req1, err := http.NewRequestWithContext(ctx, http.MethodGet, loginURL, nil)
	if err != nil {
		return Result{}, err
	}
	req1.Header.Set("User-Agent", defaultUserAgent)
	resp1, err := client.Do(req1)
	if err != nil {
		return Result{}, fmt.Errorf("fetch CAS login page: %w", err)
	}
	body1, err := io.ReadAll(resp1.Body)
	_ = resp1.Body.Close()
	if err != nil {
		return Result{}, err
	}
	form, err := ParseLoginForm(body1)
	if err != nil {
		return Result{}, err
	}

	captchaURL := baseURL + "/authserver/checkNeedCaptcha.htl?" + url.Values{"username": {username}}.Encode()
	req2, err := http.NewRequestWithContext(ctx, http.MethodGet, captchaURL, nil)
	if err != nil {
		return Result{}, err
	}
	req2.Header.Set("User-Agent", defaultUserAgent)
	resp2, err := client.Do(req2)
	if err != nil {
		return Result{}, fmt.Errorf("check captcha requirement: %w", err)
	}
	var captcha struct {
		IsNeed bool `json:"isNeed"`
	}
	err = json.NewDecoder(resp2.Body).Decode(&captcha)
	_ = resp2.Body.Close()
	if err != nil {
		return Result{}, fmt.Errorf("decode captcha check: %w", err)
	}
	if captcha.IsNeed {
		return Result{}, fmt.Errorf("%w: visit %s", ErrCaptchaRequired, loginURL)
	}

	prefix, err := randomSaltString(64)
	if err != nil {
		return Result{}, err
	}
	iv, err := randomSaltString(16)
	if err != nil {
		return Result{}, err
	}
	encrypted, err := EncryptPassword([]byte(prefix+password), []byte(form.Salt), []byte(iv))
	if err != nil {
		return Result{}, err
	}
	delete(form.Fields, "passwordText")
	form.Fields["username"] = username
	form.Fields["password"] = base64.StdEncoding.EncodeToString(encrypted)

	values := url.Values{}
	for k, v := range form.Fields {
		values.Set(k, v)
	}
	req3, err := http.NewRequestWithContext(ctx, http.MethodPost, loginURL, strings.NewReader(values.Encode()))
	if err != nil {
		return Result{}, err
	}
	req3.Header.Set("User-Agent", defaultUserAgent)
	req3.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req3.Header.Set("Referer", loginURL)
	req3.Header.Set("Origin", baseURL)

	resp3, err := client.Do(req3)
	if err != nil {
		return Result{}, fmt.Errorf("submit CAS login: %w", err)
	}
	location := resp3.Header.Get("Location")
	if location == "" {
		body3, _ := io.ReadAll(io.LimitReader(resp3.Body, 256*1024))
		_ = resp3.Body.Close()
		if tip := extractErrorTip(body3); tip != "" {
			return Result{}, fmt.Errorf("%w: HTTP %d (%s)", ErrAuthFailed, resp3.StatusCode, tip)
		}
		return Result{}, fmt.Errorf("%w: HTTP %d (no redirect Location)", ErrAuthFailed, resp3.StatusCode)
	}
	_ = resp3.Body.Close()
	return NormalizeCallback(location, expectedVPNHost)
}
