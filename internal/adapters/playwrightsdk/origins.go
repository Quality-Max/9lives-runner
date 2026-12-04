package playwrightsdk

import (
	"fmt"
	"net/netip"
	"net/url"
	"regexp"
	"strconv"
	"strings"

	"github.com/Quality-Max/9lives-runner/internal/runner"
)

const maxOrigins = 32
const maxOriginBytes = 280
const maxOriginCount = 1000000

// DNS names are serialized as ASCII by the browser. Restrict explicit policy
// input to unambiguous ASCII host names or IP literals.
var dnsOriginHost = regexp.MustCompile(`^[a-z0-9_.-]+$`)
var numericHostLabel = regexp.MustCompile(`^([0-9]+|0x[0-9a-f]*)$`)

func CanonicalOrigin(raw string) (string, error) {
	bad := fmt.Errorf("expected a bare http, https, ws or wss origin with an ASCII hostname and optional port")
	if len(raw) > maxOriginBytes || strings.ContainsAny(raw, "?#@\\%") {
		return "", bad
	}
	u, err := url.Parse(raw)
	if err != nil || u.Host == "" || u.User != nil || (u.Path != "" && u.Path != "/") {
		return "", bad
	}
	port := u.Port()
	switch u.Scheme {
	case "http", "ws":
		if port == "80" {
			port = ""
		}
	case "https", "wss":
		if port == "443" {
			port = ""
		}
	default:
		return "", bad
	}
	host := strings.ToLower(u.Hostname())
	if strings.HasSuffix(u.Host, ":") || (strings.HasPrefix(u.Host, "[") && !strings.Contains(host, ":")) {
		return "", bad
	}
	if strings.Contains(host, ":") {
		ip, err := netip.ParseAddr(host)
		if err != nil || !ip.Is6() {
			return "", bad
		}
		// Browser IPv6 serialization compresses zero runs and writes mapped
		// addresses in hexadecimal. net.IP.String would convert those to IPv4.
		if ip.Is4In6() {
			bytes := ip.As16()
			host = fmt.Sprintf("::ffff:%x:%x", uint16(bytes[12])<<8|uint16(bytes[13]), uint16(bytes[14])<<8|uint16(bytes[15]))
		} else {
			host = ip.String()
		}
		host = "[" + host + "]"
	} else if !dnsOriginHost.MatchString(host) {
		return "", bad
	}
	if !strings.HasPrefix(host, "[") {
		trimmed := strings.TrimSuffix(host, ".")
		last := trimmed[strings.LastIndexByte(trimmed, '.')+1:]
		if numericHostLabel.MatchString(last) {
			ip, err := netip.ParseAddr(host)
			if err != nil || !ip.Is4() || ip.String() != host {
				return "", bad
			}
		}
	}
	if port != "" {
		n, err := strconv.Atoi(port)
		if err != nil || n < 0 || n > 65535 {
			return "", bad
		}
		if ((u.Scheme == "http" || u.Scheme == "ws") && n != 80) ||
			((u.Scheme == "https" || u.Scheme == "wss") && n != 443) {
			host += ":" + strconv.Itoa(n)
		}
	}
	return u.Scheme + "://" + host, nil
}

func validOriginSummary(summary runner.BrowserOrigins, allowed map[string]bool) bool {
	if summary.Origins == nil || len(summary.Origins) > maxOrigins || (summary.Blocked && len(allowed) == 0) {
		return false
	}
	seen := map[string]bool{}
	blocked := false
	for _, entry := range summary.Origins {
		canonical, err := CanonicalOrigin(entry.Origin)
		if err != nil || canonical != entry.Origin || seen[entry.Origin] ||
			entry.Count < 0 || entry.Count > maxOriginCount || entry.Blocked < 0 || entry.Blocked > maxOriginCount ||
			(entry.Count == 0 && entry.Blocked == 0) || (entry.Blocked > 0 && (len(allowed) == 0 || allowed[entry.Origin])) {
			return false
		}
		seen[entry.Origin] = true
		blocked = blocked || entry.Blocked > 0
	}
	return (!blocked || summary.Blocked) && (summary.Truncated || blocked == summary.Blocked)
}
