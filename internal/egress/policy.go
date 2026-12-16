// Package egress centralizes the outbound HTTP policy for operator-configured
// endpoints (custom AI providers): URL validation, SSRF-safe dialing, redirect
// validation, bounded response reads and explicit deployment opt-in for local
// destinations.
package egress

import (
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"strings"
	"syscall"
	"time"
)

// MaxResponseBytes caps how much of an upstream response is read into memory.
const MaxResponseBytes = 4 << 20 // 4 MiB

// Policy controls outbound requests to configurable destinations.
type Policy struct {
	// AllowLocal permits loopback/private destinations. It is false by default
	// and must be enabled explicitly by the deployment.
	AllowLocal bool
}

// nonPublicPrefixes lists reserved/non-public ranges that net.IP.IsPrivate
// does not cover. They stay blocked by default like loopback/private and are
// released only by the explicit AllowLocal deployment opt-in.
var nonPublicPrefixes = []*net.IPNet{
	mustParseCIDR("0.0.0.0/8"),       // "this network" RFC 1122
	mustParseCIDR("100.64.0.0/10"),   // shared address space (CGNAT) RFC 6598
	mustParseCIDR("192.0.0.0/24"),    // IETF protocol assignments RFC 6890
	mustParseCIDR("192.0.2.0/24"),    // TEST-NET-1 RFC 5737
	mustParseCIDR("192.88.99.0/24"),  // 6to4 relay anycast (deprecated RFC 7526)
	mustParseCIDR("198.18.0.0/15"),   // benchmarking RFC 2544
	mustParseCIDR("198.51.100.0/24"), // TEST-NET-2 RFC 5737
	mustParseCIDR("203.0.113.0/24"),  // TEST-NET-3 RFC 5737
	mustParseCIDR("240.0.0.0/4"),     // reserved for future use and limited broadcast
	mustParseCIDR("100::/64"),        // discard-only RFC 6666
	mustParseCIDR("2001::/32"),       // Teredo tunneling and IANA special use RFC 4380
	mustParseCIDR("2001:db8::/32"),   // documentation RFC 3849
	mustParseCIDR("2002::/16"),       // 6to4 RFC 3056
	mustParseCIDR("fec0::/10"),       // deprecated site-local RFC 3879
	mustParseCIDR("64:ff9b::/96"),    // NAT64 well-known prefix RFC 6052
	mustParseCIDR("64:ff9b:1::/48"),  // local-use NAT64 RFC 8215
}

func mustParseCIDR(cidr string) *net.IPNet {
	_, network, err := net.ParseCIDR(cidr)
	if err != nil {
		panic(err)
	}
	return network
}

func isNonPublicIP(ip net.IP) bool {
	for _, prefix := range nonPublicPrefixes {
		if prefix.Contains(ip) {
			return true
		}
	}
	return false
}

// isBlockedIP reports whether ip must not be dialed. Link-local (cloud
// metadata), multicast and unspecified addresses are always blocked; loopback,
// private and reserved non-public ranges are blocked unless the deployment
// authorized local endpoints.
func isBlockedIP(ip net.IP, allowLocal bool) bool {
	if ip == nil || ip.IsUnspecified() || ip.IsLinkLocalUnicast() ||
		ip.IsLinkLocalMulticast() || ip.IsMulticast() {
		return true
	}
	if allowLocal {
		return false
	}
	return ip.IsLoopback() || ip.IsPrivate() || isNonPublicIP(ip)
}

// NormalizeAPIKey trims trailing HTTP whitespace (spaces and tabs). net/http
// strips that whitespace from header values when writing the request, so the
// same effective value must be used to build the Authorization header and to
// filter reflected credentials from responses.
func NormalizeAPIKey(raw string) string {
	return strings.TrimRight(raw, " \t")
}

// NewHTTPClient validates each dialed IP and confines redirects to the
// original origin. Disposable clients do not pool idle connections.
func NewHTTPClient(policy Policy, timeout time.Duration) *http.Client {
	dialer := &net.Dialer{Timeout: 15 * time.Second}
	dialer.Control = func(_, address string, _ syscall.RawConn) error {
		host, _, err := net.SplitHostPort(address)
		if err != nil {
			return err
		}
		ip := net.ParseIP(host)
		if isBlockedIP(ip, policy.AllowLocal) {
			return fmt.Errorf("blocked non-routable address: %s", host)
		}
		return nil
	}

	client := &http.Client{
		Timeout: timeout,
		Transport: &http.Transport{
			DialContext:           dialer.DialContext,
			TLSHandshakeTimeout:   15 * time.Second,
			ResponseHeaderTimeout: timeout,
			DisableKeepAlives:     true,
		},
	}
	client.CheckRedirect = func(req *http.Request, via []*http.Request) error {
		if len(via) >= 5 {
			return fmt.Errorf("too many redirects")
		}
		if err := validateRequestURL(req.URL); err != nil {
			return err
		}
		// Block before sending anything, including a replayed POST body on 307/308.
		if len(via) > 0 && (req.URL.Scheme != via[0].URL.Scheme ||
			!strings.EqualFold(req.URL.Host, via[0].URL.Host)) {
			return fmt.Errorf("redirect outside the original origin")
		}
		return nil
	}
	return client
}

// ReadLimited reads at most limit bytes from r, returning an error when the
// body exceeds the limit instead of buffering an unbounded response.
func ReadLimited(r io.Reader, limit int64) ([]byte, error) {
	data, err := io.ReadAll(io.LimitReader(r, limit+1))
	if err != nil {
		return nil, err
	}
	if int64(len(data)) > limit {
		return nil, fmt.Errorf("response exceeds %d bytes", limit)
	}
	return data, nil
}

// NormalizeBaseURL validates an operator-configured OpenAI-compatible base URL
// and returns its canonical form: http/https scheme, host present, no
// userinfo, no query, no fragment, no ".." path segments and no trailing slash.
func NormalizeBaseURL(raw string) (string, error) {
	raw = strings.TrimSpace(raw)
	u, err := url.Parse(raw)
	if err != nil {
		return "", fmt.Errorf("invalid base URL")
	}
	u.Scheme = strings.ToLower(u.Scheme)
	if u.Scheme != "http" && u.Scheme != "https" {
		return "", fmt.Errorf("base URL must use http or https")
	}
	if u.Hostname() == "" {
		return "", fmt.Errorf("base URL must include a host")
	}
	if u.User != nil {
		return "", fmt.Errorf("base URL must not include credentials")
	}
	// url.Parse drops an empty fragment, so reject a literal '#' delimiter too.
	if strings.Contains(raw, "#") || u.RawQuery != "" || u.ForceQuery || u.Fragment != "" {
		return "", fmt.Errorf("base URL must not include query or fragment")
	}
	for _, seg := range strings.Split(u.Path, "/") {
		if seg == ".." {
			return "", fmt.Errorf("base URL path must not contain '..'")
		}
	}
	// Trim literal slashes from the escaped path only: decoding %2F into a
	// separator would reroute the request. Path is derived from the trimmed
	// escaped form so Path/RawPath stay in sync.
	escaped := strings.TrimRight(u.EscapedPath(), "/")
	decoded, err := url.PathUnescape(escaped)
	if err != nil {
		return "", fmt.Errorf("invalid base URL")
	}
	u.Path = decoded
	u.RawPath = escaped
	return u.String(), nil
}

// BuildEndpoint appends an API path (e.g. "/models") to baseURL using URL path
// semantics instead of string concatenation.
func BuildEndpoint(baseURL, endpoint string) (string, error) {
	normalized, err := NormalizeBaseURL(baseURL)
	if err != nil {
		return "", err
	}
	u, err := url.Parse(normalized)
	if err != nil {
		return "", fmt.Errorf("invalid base URL")
	}
	if !strings.HasPrefix(endpoint, "/") {
		endpoint = "/" + endpoint
	}
	// Compose in escaped form so %2F survives the join, keeping Path/RawPath in sync.
	escaped := u.EscapedPath()
	decoded, err := url.PathUnescape(escaped)
	if err != nil {
		return "", fmt.Errorf("invalid base URL")
	}
	// Escape the suffix: an unescaped one invalidates RawPath and the stdlib
	// re-escapes the base, turning %2F into a separator.
	suffix := (&url.URL{Path: endpoint}).EscapedPath()
	u.Path = decoded + endpoint
	u.RawPath = escaped + suffix
	return u.String(), nil
}

func validateRequestURL(u *url.URL) error {
	if u == nil {
		return fmt.Errorf("empty redirect URL")
	}
	scheme := strings.ToLower(u.Scheme)
	if scheme != "http" && scheme != "https" {
		return fmt.Errorf("redirect URL must use http or https")
	}
	if u.Host == "" {
		return fmt.Errorf("redirect URL must include a host")
	}
	if u.User != nil {
		return fmt.Errorf("redirect URL must not include credentials")
	}
	return nil
}
