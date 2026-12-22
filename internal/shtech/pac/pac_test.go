package pac

import (
	"encoding/json"
	"io"
	"net"
	"net/http"
	"slices"
	"strings"
	"testing"

	"github.com/mythologyli/zju-connect/client"
)

func TestFilterSpecificDomainsDropsBroadTLDsAndInvalidEntries(t *testing.T) {
	kept, dropped := FilterSpecificDomains([]string{
		"library.shanghaitech.edu.cn",
		"supply.ncpss.org",
		"*.CT.Ctrip.Com",
		".com",
		".org",
		".gov",
		".cn",
		".net",
		"com",
		"10.15.44.1",
		"bad domain.com",
		"",
	})
	want := []string{"ct.ctrip.com", "library.shanghaitech.edu.cn", "supply.ncpss.org"}
	if !slices.Equal(kept, want) {
		t.Fatalf("kept = %v, want %v", kept, want)
	}
	if dropped != 8 {
		t.Fatalf("dropped = %d, want 8", dropped)
	}
}

func TestBuildRuleSetAndAcademicToggleAndPrecedence(t *testing.T) {
	rs := BuildRuleSet(RuleOptions{
		ProxyAddr: "127.0.0.1:11081",
		ServerDomains: []string{
			"supply.ncpss.org",
			"ct.ctrip.com",
			".com",
			".org",
			".gov",
			".cn",
			".net",
			"ids.shanghaitech.edu.cn",
		},
		CustomProxyDomains:  []string{"custom-journal.edu", "vpn.shanghaitech.edu.cn"},
		CustomDirectDomains: []string{"ct.ctrip.com", "ieee.org"},
		BlockedGatewayIPs:   []string{"59.78.171.241:441", "119.78.254.241:441", "59.78.171.240"},
		IPResources: []client.IPResource{
			{IPMin: net.ParseIP("10.15.0.0"), IPMax: net.ParseIP("10.15.255.255")},
			{IPMin: net.ParseIP("59.78.171.0"), IPMax: net.ParseIP("59.78.171.255")},
			{IPMin: net.ParseIP("0.0.0.0"), IPMax: net.ParseIP("255.255.255.255")},
			{IPMin: net.ParseIP("127.0.0.0"), IPMax: net.ParseIP("127.255.255.255")},
		},
	})

	if rs.Stats.FilteredTLDs != 5 {
		t.Fatalf("FilteredTLDs = %d, want 5", rs.Stats.FilteredTLDs)
	}
	for _, mustProxy := range []string{"shanghaitech.edu.cn", "supply.ncpss.org", "nature.com", "cnki.net", "custom-journal.edu"} {
		if !slices.Contains(rs.ProxyDomains, mustProxy) {
			t.Errorf("expected %q in ProxyDomains", mustProxy)
		}
	}
	for _, mustNotProxy := range []string{"com", "org", "cn", "ids.shanghaitech.edu.cn", "vpn.shanghaitech.edu.cn", "ct.ctrip.com", "ieee.org", "github.com", "bilibili.com", "google.com"} {
		if slices.Contains(rs.ProxyDomains, mustNotProxy) {
			t.Errorf("must NOT include %q in ProxyDomains", mustNotProxy)
		}
	}
	for _, mustDirect := range []string{"ids.shanghaitech.edu.cn", "vpn.shanghaitech.edu.cn", "ct.ctrip.com", "ieee.org"} {
		if !slices.Contains(rs.DirectDomains, mustDirect) {
			t.Errorf("expected %q in DirectDomains", mustDirect)
		}
	}
	for _, c := range rs.ProxyCIDRs {
		if c.Prefix == "0.0.0.0/0" || strings.HasPrefix(c.Prefix, "127.") {
			t.Fatalf("broad/loopback prefix leaked into PAC: %+v", c)
		}
		_, ipNet, _ := net.ParseCIDR(c.Prefix)
		if ipNet.Contains(net.ParseIP("59.78.171.241")) || ipNet.Contains(net.ParseIP("59.78.171.240")) {
			t.Fatalf("blocked gateway IP must be carved out of %s", c.Prefix)
		}
	}
	if !slices.Contains(rs.DirectIPs, "59.78.171.241") || !slices.Contains(rs.DirectIPs, "119.78.254.241") {
		t.Fatalf("expected gateway IPs in DirectIPs, got %v", rs.DirectIPs)
	}

	minimal := BuildRuleSet(RuleOptions{
		ProxyAddr:                     "127.0.0.1:11081",
		DisableBuiltinAcademicDomains: true,
	})
	if slices.Contains(minimal.ProxyDomains, "nature.com") || minimal.Stats.AcademicDomains != 0 {
		t.Fatalf("DisableBuiltinAcademicDomains should exclude nature.com, got %v", minimal.ProxyDomains)
	}
	if !slices.Contains(minimal.ProxyDomains, "shanghaitech.edu.cn") {
		t.Fatal("campus domain shanghaitech.edu.cn must always be included")
	}
}

func TestRenderPACIsES5AndAvoidsDNSResolve(t *testing.T) {
	rs := BuildRuleSet(RuleOptions{
		ProxyAddr:         "127.0.0.1:11081",
		ServerDomains:     []string{".com", "supply.ncpss.org"},
		BlockedGatewayIPs: []string{"59.78.171.241:441"},
	})
	script := RenderPAC(rs)
	for _, forbidden := range []string{"dnsResolve(", "let ", "const ", "=>", ".includes("} {
		if strings.Contains(script, forbidden) {
			t.Fatalf("PAC script must stay ES5 and DNS-free; found %q", forbidden)
		}
	}
	for _, required := range []string{
		"function FindProxyForURL(url, host)",
		`"PROXY 127.0.0.1:11081; DIRECT"`,
		`"ids.shanghaitech.edu.cn"`,
		`"shanghaitech.edu.cn"`,
		`"supply.ncpss.org"`,
		`"59.78.171.241"`,
		`isInNet(host, PROXY_CIDRS[j][0], PROXY_CIDRS[j][1])`,
		`"10.15.0.0", "255.255.0.0"`,
	} {
		if !strings.Contains(script, required) {
			t.Fatalf("expected %s in PAC script:\n%s", required, script)
		}
	}
	// Ensure direct checks run before proxy checks.
	if strings.Index(script, "matchesDomainList(host, DIRECT_DOMAINS)") > strings.Index(script, "matchesDomainList(host, PROXY_DOMAINS)") {
		t.Fatal("DIRECT_DOMAINS check must precede PROXY_DOMAINS check")
	}
}

func TestPACServerEndpointsAndLiveUpdate(t *testing.T) {
	srv, err := StartServer("127.0.0.1:0", BuildRuleSet(RuleOptions{ProxyAddr: "127.0.0.1:11081"}))
	if err != nil {
		t.Fatal(err)
	}
	defer srv.Close()

	resp, err := http.Get(srv.URL())
	if err != nil {
		t.Fatal(err)
	}
	body, _ := io.ReadAll(resp.Body)
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("GET /proxy.pac status=%d", resp.StatusCode)
	}
	if ct := resp.Header.Get("Content-Type"); !strings.Contains(ct, "x-ns-proxy-autoconfig") {
		t.Fatalf("unexpected Content-Type: %q", ct)
	}
	if strings.Contains(string(body), "my-lab.example.org") {
		t.Fatal("did not expect custom domain before Update")
	}

	srv.Update(BuildRuleSet(RuleOptions{
		ProxyAddr:          "127.0.0.1:11081",
		CustomProxyDomains: []string{"my-lab.example.org"},
	}))
	r2, err := http.Get("http://" + srv.Addr() + "/pac/rules.json")
	if err != nil {
		t.Fatal(err)
	}
	defer r2.Body.Close()
	var rs RuleSet
	if err := json.NewDecoder(r2.Body).Decode(&rs); err != nil {
		t.Fatal(err)
	}
	if !slices.Contains(rs.ProxyDomains, "my-lab.example.org") {
		t.Fatalf("expected updated domain in /pac/rules.json, got %v", rs.ProxyDomains)
	}
}
