package pac

import (
	"encoding/json"
	"fmt"
	"net"
	"sort"
	"strings"

	"github.com/mythologyli/zju-connect/client"
	"inet.af/netaddr"
)

// DefaultCampusDomains are always routed through shtech-connect in PAC mode
// (excluding auth/VPN gateway hosts listed in alwaysDirectDomains).
var DefaultCampusDomains = []string{
	"shanghaitech.edu.cn",
}

// alwaysDirectDomains must bypass the local proxy to avoid CAS/VPN lockout loops.
var alwaysDirectDomains = []string{
	"ids.shanghaitech.edu.cn",
	"vpn.shanghaitech.edu.cn",
}

// DefaultCampusSubnets provide campus literal-IP coverage even before server
// IP resources finish refreshing or when rendering offline PAC previews.
var DefaultCampusSubnets = []string{
	"10.13.0.0/16",
	"10.15.0.0/16",
	"10.19.0.0/16",
}

// DefaultAcademicDomains lists subscription-gated research publishers, journal
// platforms, scholarly databases, and society proceedings commonly requiring
// campus IP authentication. Open-access and general consumer sites stay DIRECT.
var DefaultAcademicDomains = []string{
	// Comprehensive publishers & full-text platforms
	"aaas.org",
	"annualreviews.org",
	"atypon.com",
	"brill.com",
	"cambridge.org",
	"degruyter.com",
	"degruyterbrill.com",
	"ebscohost.com",
	"elsevier.com",
	"emerald.com",
	"ezproxy.org",
	"gale.com",
	"highwirepress.com",
	"ingentaconnect.com",
	"journals.uchicago.edu",
	"jstor.org",
	"karger.com",
	"liebertpub.com",
	"literatumonline.com",
	"mitpressjournals.org",
	"muse.jhu.edu",
	"nature.com",
	"oup.com",
	"ovid.com",
	"oxfordjournals.org",
	"pnas.org",
	"projecteuclid.org",
	"proquest.com",
	"royalsocietypublishing.org",
	"sagepub.com",
	"science.org",
	"sciencedirect.com",
	"silverchair.com",
	"springer.com",
	"springerlink.com",
	"tandfonline.com",
	"taylorandfrancis.com",
	"thieme-connect.com",
	"wiley.com",
	"worldscientific.com",

	// CS, engineering, optics & standards / proceedings
	"acm.org",
	"aiaa.org",
	"asce.org",
	"ascelibrary.org",
	"asme.org",
	"astm.org",
	"begellhouse.com",
	"computer.org",
	"engineeringvillage.com",
	"ieee.org",
	"igi-global.com",
	"iospress.com",
	"iospress.nl",
	"iso.org",
	"morganclaypool.com",
	"nowpublishers.com",
	"onepetro.org",
	"optica.org",
	"osapublishing.org",
	"sae.org",
	"siam.org",
	"spiedigitallibrary.org",
	"usenix.org",

	// Physics, chemistry, materials & earth sciences
	"acs.org",
	"agu.org",
	"aip.org",
	"aps.org",
	"asm.org",
	"ecsdl.org",
	"electrochem.org",
	"geoscienceworld.org",
	"iop.org",
	"iucr.org",
	"minersoc.org",
	"reaxys.com",
	"rsc.org",

	// Mathematics
	"ams.org",
	"ems.press",
	"londmathsoc.org",
	"msp.org",
	"zbmath.org",

	// Life sciences & medicine
	"aacrjournals.org",
	"ahajournals.org",
	"ashpublications.org",
	"biochemj.org",
	"biologists.com",
	"bmj.com",
	"cas.org",
	"cell.com",
	"clinicalkey.com",
	"cochranelibrary.com",
	"cshlp.org",
	"embopress.org",
	"f1000.com",
	"jamanetwork.com",
	"jove.com",
	"nejm.org",
	"physiology.org",
	"rupress.org",
	"thelancet.com",
	"uptodate.com",

	// Citation & indexing databases
	"clarivate.com",
	"dimensions.ai",
	"informs.org",
	"scopus.com",
	"webofknowledge.com",
	"webofscience.com",

	// Chinese academic databases
	"airitilibrary.com",
	"chaoxing.com",
	"cnki.net",
	"duxiu.com",
	"ncpssd.cn",
	"nstl.gov.cn",
	"pkulaw.com",
	"rdfybk.com",
	"sinomed.ac.cn",
	"sslibrary.com",
	"wanfang.com.cn",
	"wanfangdata.com.cn",
	"wkinfo.com.cn",
	"cqvip.com",
}

// CIDR describes a normalized IPv4 network for PAC isInNet matching.
type CIDR struct {
	Prefix string `json:"prefix"`
	Net    string `json:"net"`
	Mask   string `json:"mask"`
}

// RuleOptions gathers every input that shapes the generated PAC script.
type RuleOptions struct {
	ProxyAddr                     string
	ServerDomains                 []string
	IPResources                   []client.IPResource
	ServerCIDRs                   []string
	CustomProxyDomains            []string
	CustomDirectDomains           []string
	DisableBuiltinAcademicDomains bool
	BlockedGatewayIPs             []string
}

// RuleStats summarizes how each category contributed to the compiled RuleSet.
type RuleStats struct {
	CampusDomains   int `json:"campus_domains"`
	ServerDomains   int `json:"server_domains"`
	FilteredTLDs    int `json:"filtered_tlds"`
	AcademicDomains int `json:"academic_domains"`
	CustomDomains   int `json:"custom_domains"`
	TotalDomains    int `json:"total_domains"`
	DirectDomains   int `json:"direct_domains"`
	ProxyCIDRs      int `json:"proxy_cidrs"`
	DirectIPs       int `json:"direct_ips"`
}

// RuleSet is the deterministic, compiled PAC policy.
type RuleSet struct {
	ProxyAddr     string    `json:"proxy_addr"`
	DirectDomains []string  `json:"direct_domains"`
	ProxyDomains  []string  `json:"proxy_domains"`
	ProxyCIDRs    []CIDR    `json:"proxy_cidrs"`
	DirectIPs     []string  `json:"direct_ips"`
	Stats         RuleStats `json:"stats"`
}

func normalizeDomain(raw string) (string, bool) {
	d := strings.ToLower(strings.TrimSpace(raw))
	d = strings.TrimPrefix(d, "*.")
	d = strings.Trim(d, ".")
	if d == "" || strings.ContainsAny(d, " \t\r\n/*:?#@") {
		return "", false
	}
	if net.ParseIP(d) != nil {
		return "", false
	}
	// Reject bare TLDs / single-label entries such as ".com", ".org", ".gov", ".cn", ".net"
	// because ShanghaiTech aTrust lists them as broad catch-all rules; including them in PAC
	// would effectively turn PAC back into a global proxy.
	if !strings.Contains(d, ".") {
		return "", false
	}
	return d, true
}

// FilterSpecificDomains normalizes and deduplicates domains, discarding bare
// TLDs, IP literals, wildcards, and empty entries. It also returns how many
// non-empty entries were discarded as overly broad / invalid.
func FilterSpecificDomains(raw []string) (kept []string, filtered int) {
	seen := make(map[string]struct{}, len(raw))
	for _, entry := range raw {
		if strings.TrimSpace(entry) == "" {
			continue
		}
		d, ok := normalizeDomain(entry)
		if !ok {
			filtered++
			continue
		}
		if _, dup := seen[d]; dup {
			continue
		}
		seen[d] = struct{}{}
		kept = append(kept, d)
	}
	sort.Strings(kept)
	return kept, filtered
}

func isAlwaysDirectDomain(d string) bool {
	for _, h := range alwaysDirectDomains {
		if d == h {
			return true
		}
	}
	return false
}

func isExcludedIPv4Prefix(p netaddr.IPPrefix) bool {
	if !p.IP().Is4() {
		return true
	}
	// Reject overly broad prefixes (0.0.0.0/0 .. /7) to avoid hijacking the internet.
	if p.Bits() < 8 {
		return true
	}
	for _, bad := range []string{"127.0.0.0/8", "169.254.0.0/16", "224.0.0.0/4", "240.0.0.0/4"} {
		bp := netaddr.MustParseIPPrefix(bad)
		if p.Overlaps(bp) && bp.Contains(p.IP()) {
			return true
		}
	}
	return false
}

// ConvertIPResources turns aTrust IPv4 ranges and fallback campus subnets into
// minimal aligned CIDR blocks, excluding broad/reserved ranges and gateway IPs.
func ConvertIPResources(resources []client.IPResource, extraCIDRs []string, blockedIPs []string) ([]CIDR, []string) {
	var builder netaddr.IPSetBuilder
	for _, raw := range extraCIDRs {
		if p, err := netaddr.ParseIPPrefix(strings.TrimSpace(raw)); err == nil && !isExcludedIPv4Prefix(p) {
			builder.AddPrefix(p)
		}
	}
	for _, r := range resources {
		min4 := r.IPMin.To4()
		max4 := r.IPMax.To4()
		if min4 == nil || max4 == nil {
			continue
		}
		lo, ok1 := netaddr.FromStdIP(min4)
		hi, ok2 := netaddr.FromStdIP(max4)
		if !ok1 || !ok2 || hi.Less(lo) {
			continue
		}
		for _, p := range netaddr.IPRangeFrom(lo, hi).Prefixes() {
			if !isExcludedIPv4Prefix(p) {
				builder.AddPrefix(p)
			}
		}
	}
	// Remove reserved non-routable blocks if a larger range overlapped them.
	for _, bad := range []string{"127.0.0.0/8", "169.254.0.0/16", "224.0.0.0/4", "240.0.0.0/4"} {
		builder.RemovePrefix(netaddr.MustParseIPPrefix(bad))
	}

	directIPSet := make(map[string]struct{}, len(blockedIPs))
	for _, raw := range blockedIPs {
		host := strings.TrimSpace(raw)
		if h, _, err := net.SplitHostPort(host); err == nil {
			host = h
		}
		ip, err := netaddr.ParseIP(host)
		if err != nil {
			continue
		}
		if ip.Is4() {
			builder.Remove(ip)
		}
		directIPSet[ip.String()] = struct{}{}
	}
	directIPs := make([]string, 0, len(directIPSet))
	for ip := range directIPSet {
		directIPs = append(directIPs, ip)
	}
	sort.Strings(directIPs)

	ipSet, err := builder.IPSet()
	if err != nil {
		return nil, directIPs
	}
	prefixes := ipSet.Prefixes()
	cidrs := make([]CIDR, 0, len(prefixes))
	for _, p := range prefixes {
		stdNet := p.IPNet()
		cidrs = append(cidrs, CIDR{
			Prefix: p.String(),
			Net:    stdNet.IP.String(),
			Mask:   net.IP(stdNet.Mask).String(),
		})
	}
	return cidrs, directIPs
}

// BuildRuleSet compiles the complete PAC RuleSet with deterministic sorting.
func BuildRuleSet(opts RuleOptions) RuleSet {
	proxyAddr := strings.TrimSpace(opts.ProxyAddr)
	if proxyAddr == "" {
		proxyAddr = "127.0.0.1:11081"
	}

	directMap := make(map[string]struct{}, len(alwaysDirectDomains)+len(opts.CustomDirectDomains))
	for _, d := range alwaysDirectDomains {
		directMap[d] = struct{}{}
	}
	customDirect, _ := FilterSpecificDomains(opts.CustomDirectDomains)
	for _, d := range customDirect {
		directMap[d] = struct{}{}
	}
	directDomains := make([]string, 0, len(directMap))
	for d := range directMap {
		directDomains = append(directDomains, d)
	}
	sort.Strings(directDomains)

	proxyMap := make(map[string]struct{})
	addDomain := func(d string) {
		if _, blocked := directMap[d]; blocked || isAlwaysDirectDomain(d) {
			return
		}
		proxyMap[d] = struct{}{}
	}

	campus, _ := FilterSpecificDomains(DefaultCampusDomains)
	for _, d := range campus {
		addDomain(d)
	}
	serverFiltered, droppedTLDs := FilterSpecificDomains(opts.ServerDomains)
	for _, d := range serverFiltered {
		addDomain(d)
	}
	academicCount := 0
	if !opts.DisableBuiltinAcademicDomains {
		academic, _ := FilterSpecificDomains(DefaultAcademicDomains)
		academicCount = len(academic)
		for _, d := range academic {
			addDomain(d)
		}
	}
	customProxy, _ := FilterSpecificDomains(opts.CustomProxyDomains)
	for _, d := range customProxy {
		addDomain(d)
	}

	proxyDomains := make([]string, 0, len(proxyMap))
	for d := range proxyMap {
		proxyDomains = append(proxyDomains, d)
	}
	sort.Strings(proxyDomains)

	extraCIDRs := make([]string, 0, len(DefaultCampusSubnets)+len(opts.ServerCIDRs))
	extraCIDRs = append(extraCIDRs, DefaultCampusSubnets...)
	extraCIDRs = append(extraCIDRs, opts.ServerCIDRs...)
	proxyCIDRs, directIPs := ConvertIPResources(opts.IPResources, extraCIDRs, opts.BlockedGatewayIPs)

	return RuleSet{
		ProxyAddr:     proxyAddr,
		DirectDomains: directDomains,
		ProxyDomains:  proxyDomains,
		ProxyCIDRs:    proxyCIDRs,
		DirectIPs:     directIPs,
		Stats: RuleStats{
			CampusDomains:   len(campus),
			ServerDomains:   len(serverFiltered),
			FilteredTLDs:    droppedTLDs,
			AcademicDomains: academicCount,
			CustomDomains:   len(customProxy),
			TotalDomains:    len(proxyDomains),
			DirectDomains:   len(directDomains),
			ProxyCIDRs:      len(proxyCIDRs),
			DirectIPs:       len(directIPs),
		},
	}
}

func jsonStringSlice(items []string) string {
	if items == nil {
		items = []string{}
	}
	b, _ := json.Marshal(items)
	return string(b)
}

// RenderPAC generates an ES5-compatible FindProxyForURL script that performs
// zero DNS lookups (no dnsResolve) so non-campus traffic stays fast and DIRECT.
func RenderPAC(rs RuleSet) string {
	var b strings.Builder
	b.WriteString("// Generated by shtech-connect (smart split-tunnel PAC mode).\n")
	b.WriteString("// Only campus IPs, shanghaitech.edu.cn, specific aTrust domains, and curated academic sites use the proxy.\n")
	b.WriteString("// All other traffic goes DIRECT with zero DNS lookup overhead.\n\n")
	fmt.Fprintf(&b, "var PROXY_TARGET = %q;\n", "PROXY "+rs.ProxyAddr+"; DIRECT")
	fmt.Fprintf(&b, "var DIRECT_DOMAINS = %s;\n", jsonStringSlice(rs.DirectDomains))
	fmt.Fprintf(&b, "var PROXY_DOMAINS = %s;\n", jsonStringSlice(rs.ProxyDomains))
	fmt.Fprintf(&b, "var DIRECT_IPS = %s;\n", jsonStringSlice(rs.DirectIPs))
	b.WriteString("var PROXY_CIDRS = [\n")
	for _, c := range rs.ProxyCIDRs {
		fmt.Fprintf(&b, "  [%q, %q],\n", c.Net, c.Mask)
	}
	b.WriteString("];\n\n")
	b.WriteString(`var IPV4_RE = /^\d{1,3}(\.\d{1,3}){3}$/;

function matchesDomainList(host, list) {
  for (var i = 0; i < list.length; i++) {
    var d = list[i];
    if (host === d || dnsDomainIs(host, "." + d)) {
      return true;
    }
  }
  return false;
}

function FindProxyForURL(url, host) {
  host = (host || "").toLowerCase().replace(/\.+$/, "");
  if (host === "" || isPlainHostName(host) || host === "localhost" || host === "127.0.0.1" || shExpMatch(host, "127.*")) {
    return "DIRECT";
  }
  if (matchesDomainList(host, DIRECT_DOMAINS)) {
    return "DIRECT";
  }
  if (IPV4_RE.test(host)) {
    for (var i = 0; i < DIRECT_IPS.length; i++) {
      if (host === DIRECT_IPS[i]) {
        return "DIRECT";
      }
    }
    for (var j = 0; j < PROXY_CIDRS.length; j++) {
      if (isInNet(host, PROXY_CIDRS[j][0], PROXY_CIDRS[j][1])) {
        return PROXY_TARGET;
      }
    }
    return "DIRECT";
  }
  if (matchesDomainList(host, PROXY_DOMAINS)) {
    return PROXY_TARGET;
  }
  return "DIRECT";
}
`)
	return b.String()
}
