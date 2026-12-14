package safenet

import (
	"context"
	"crypto/tls"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"strconv"
	"strings"
	"syscall"
	"time"
)

// Config controls dual-mode SSRF protection (D01 v1.1.0 §6.2).
type Config struct {
	CloudStrictHTTPS      bool
	AllowPrivateEndpoints bool     // Standalone/Enterprise BYOK (e.g. local Ollama); still blocks cloud metadata ranges
	AllowedPorts          []int    // Defaults to [443, 8443] when CloudStrictHTTPS is true
	AllowedHostPorts      []string // Explicit host:port allowlist ONLY for local/intranet PhaseGridBridge
	Timeout               time.Duration
	MaxResponseBodyByte   int64
}

var (
	// Hard-blocked across ALL modes (including standalone/enterprise) to defeat cloud metadata & special IPv6 bypasses.
	alwaysBlockedPrefixes = mustPrefixes(
		"0.0.0.0/8",
		"169.254.0.0/16",       // AWS/Azure/GCP/Cloud link-local metadata
		"100.64.0.0/10",        // CGNAT & Alibaba Cloud metadata 100.100.100.200
		"192.0.0.0/24",
		"192.0.2.0/24",
		"192.88.99.0/24",       // 6to4 relay anycast
		"198.18.0.0/15",
		"198.51.100.0/24",
		"203.0.113.0/24",
		"224.0.0.0/4",          // Multicast & reserved
		"240.0.0.0/4",
		"::/128",
		"::/96",                // RFC 4291 deprecated IPv4-compatible IPv6 (e.g. ::169.254.169.254)
		"::ffff:0:0:0/96",      // RFC 2765 SIIT IPv4-translated IPv6
		"64:ff9b::/96",         // NAT64
		"64:ff9b:1::/48",
		"100::/64",             // Discard-only
		"2001::/32",            // Teredo
		"2001:db8::/32",
		"2002::/16",            // 6to4
		"fe80::/10",            // IPv6 link-local
		"ff00::/8",
	)

	privateAndLoopbackPrefixes = mustPrefixes(
		"127.0.0.0/8",
		"10.0.0.0/8",
		"172.16.0.0/12",
		"192.168.0.0/16",
		"::1/128",
		"fc00::/7",
	)
)

func mustPrefixes(cidrs ...string) []netip.Prefix {
	out := make([]netip.Prefix, 0, len(cidrs))
	for _, c := range cidrs {
		out = append(out, netip.MustParsePrefix(c))
	}
	return out
}

func isIPAllowed(addr netip.Addr, allowPrivate bool) error {
	if !addr.IsValid() {
		return errors.New("invalid IP address")
	}
	if addr.Zone() != "" {
		return errors.New("IPv6 zone identifier is forbidden")
	}
	unmapped := addr.Unmap()
	for _, p := range alwaysBlockedPrefixes {
		// Allow explicit loopback ::1 only when caller allowlisted private/loopback; still block ::/128 and ::a.b.c.d.
		if allowPrivate && unmapped.IsLoopback() && unmapped.Is6() {
			continue
		}
		if p.Contains(unmapped) {
			return fmt.Errorf("target IP %s is in permanently blocked network range", unmapped.String())
		}
	}
	if !allowPrivate {
		for _, p := range privateAndLoopbackPrefixes {
			if p.Contains(addr) || p.Contains(unmapped) {
				return fmt.Errorf("target IP %s is private or loopback", unmapped.String())
			}
		}
		if !unmapped.IsGlobalUnicast() {
			return fmt.Errorf("target IP %s is not global unicast", unmapped.String())
		}
	}
	return nil
}

func hostPortExplicitlyAllowed(hostPort string, cfg Config) bool {
	if cfg.CloudStrictHTTPS {
		return false
	}
	if cfg.AllowPrivateEndpoints {
		return true
	}
	hp := strings.ToLower(strings.TrimSpace(hostPort))
	for _, allowed := range cfg.AllowedHostPorts {
		if strings.ToLower(strings.TrimSpace(allowed)) == hp {
			return true
		}
	}
	return false
}

// ValidateAndNormalizeURL validates scheme, credentials, port, and host formatting before any network dial.
func ValidateAndNormalizeURL(rawURL string, cfg Config) (string, error) {
	rawURL = strings.TrimSpace(rawURL)
	if rawURL == "" {
		return "", errors.New("URL is empty")
	}
	u, err := url.Parse(rawURL)
	if err != nil {
		return "", errors.New("malformed URL")
	}
	if u.User != nil {
		return "", errors.New("URL userinfo credentials are forbidden")
	}
	if u.Fragment != "" {
		return "", errors.New("URL fragment is forbidden")
	}
	scheme := strings.ToLower(u.Scheme)
	if cfg.CloudStrictHTTPS {
		if scheme != "https" {
			return "", errors.New("only https:// URLs are permitted in cloud mode")
		}
	} else if scheme != "https" && scheme != "http" {
		return "", errors.New("only http:// or https:// URLs are permitted")
	}

	host := u.Hostname()
	if host == "" || strings.Contains(host, "%") {
		return "", errors.New("invalid target hostname")
	}
	portStr := u.Port()
	if portStr == "" {
		if scheme == "https" {
			portStr = "443"
		} else {
			portStr = "80"
		}
	}
	portNum, err := strconv.Atoi(portStr)
	if err != nil || portNum < 1 || portNum > 65535 {
		return "", errors.New("invalid target port")
	}

	effectiveHostPort := net.JoinHostPort(host, strconv.Itoa(portNum))
	explicitAllow := hostPortExplicitlyAllowed(effectiveHostPort, cfg)

	if cfg.CloudStrictHTTPS || !explicitAllow {
		ports := cfg.AllowedPorts
		if cfg.CloudStrictHTTPS && len(ports) == 0 {
			ports = []int{443, 8443}
		}
		if len(ports) > 0 {
			okPort := false
			for _, p := range ports {
				if p == portNum {
					okPort = true
					break
				}
			}
			if !okPort {
				return "", fmt.Errorf("target port %d is not in allowed port list", portNum)
			}
		}
	}

	// Reject octal/hex/integer IP obfuscation (e.g. 0x7f000001 or 2130706433)
	if addr, parseErr := netip.ParseAddr(host); parseErr == nil {
		if err := isIPAllowed(addr, explicitAllow); err != nil {
			return "", err
		}
	} else if isAllDigitsOrHexIP(host) {
		return "", errors.New("non-canonical numeric IP representation is forbidden")
	}

	return u.String(), nil
}

func isAllDigitsOrHexIP(host string) bool {
	parts := strings.Split(host, ".")
	allNum := true
	for _, p := range parts {
		if p == "" {
			return false
		}
		if strings.HasPrefix(strings.ToLower(p), "0x") || (len(p) > 1 && p[0] == '0') {
			_, err := strconv.ParseInt(p, 0, 64)
			if err == nil {
				return true
			}
		}
		for _, r := range p {
			if r < '0' || r > '9' {
				allNum = false
			}
		}
	}
	return allNum && len(parts) != 4
}

type maxBytesReadCloser struct {
	rc  io.ReadCloser
	lim io.Reader
}

func (m *maxBytesReadCloser) Read(p []byte) (int, error) {
	return m.lim.Read(p)
}

func (m *maxBytesReadCloser) Close() error {
	return m.rc.Close()
}

type safeRoundTripper struct {
	cfg  Config
	base http.RoundTripper
}

func (s *safeRoundTripper) RoundTrip(req *http.Request) (*http.Response, error) {
	if req == nil || req.URL == nil {
		return nil, errors.New("nil request URL")
	}
	if _, err := ValidateAndNormalizeURL(req.URL.String(), s.cfg); err != nil {
		return nil, err
	}
	resp, err := s.base.RoundTrip(req)
	if err != nil {
		return nil, err
	}
	maxBytes := s.cfg.MaxResponseBodyByte
	if maxBytes <= 0 {
		maxBytes = 2 << 20 // Default 2 MiB safety cap
	}
	if resp.Body != nil {
		resp.Body = &maxBytesReadCloser{
			rc:  resp.Body,
			lim: io.LimitReader(resp.Body, maxBytes),
		}
	}
	return resp, nil
}

// NewSafeHTTPClient is an alias for NewClient.
func NewSafeHTTPClient(cfg Config) *http.Client {
	return NewClient(cfg)
}

// NewClient constructs a zero-TOCTOU DNS-pinning HTTP client with redirect & proxy blocking.
func NewClient(cfg Config) *http.Client {
	timeout := cfg.Timeout
	if timeout <= 0 {
		timeout = 15 * time.Second
	}

	baseDialer := &net.Dialer{
		Timeout:   minDur(timeout, 8*time.Second),
		KeepAlive: 30 * time.Second,
	}

	transport := &http.Transport{
		Proxy:             nil, // Physically ignore HTTP_PROXY / HTTPS_PROXY environment variables
		DisableKeepAlives: false,
		MaxIdleConns:      32,
		IdleConnTimeout:   60 * time.Second,
		TLSClientConfig: &tls.Config{
			MinVersion: tls.VersionTLS12,
		},
		DialContext: func(ctx context.Context, network, addr string) (net.Conn, error) {
			host, portStr, err := net.SplitHostPort(addr)
			if err != nil {
				return nil, fmt.Errorf("invalid dial address: %w", err)
			}
			allowPriv := hostPortExplicitlyAllowed(net.JoinHostPort(host, portStr), cfg)

			ips, err := net.DefaultResolver.LookupNetIP(ctx, "ip", host)
			if err != nil || len(ips) == 0 {
				return nil, fmt.Errorf("DNS lookup failed for %s", host)
			}
			// Every returned DNS A/AAAA record must pass IP validation (anti-DNS-rebinding).
			for _, ip := range ips {
				if err := isIPAllowed(ip, allowPriv); err != nil {
					return nil, err
				}
			}
			checkedDialer := &net.Dialer{
				Timeout:   baseDialer.Timeout,
				KeepAlive: baseDialer.KeepAlive,
				Control: func(network, address string, c syscall.RawConn) error {
					h, _, splitErr := net.SplitHostPort(address)
					if splitErr != nil {
						return splitErr
					}
					parsed, parseErr := netip.ParseAddr(h)
					if parseErr != nil {
						return parseErr
					}
					return isIPAllowed(parsed, allowPriv)
				},
			}
			var lastErr error
			for _, ip := range ips {
				pinnedTarget := net.JoinHostPort(ip.Unmap().String(), portStr)
				conn, dialErr := checkedDialer.DialContext(ctx, network, pinnedTarget)
				if dialErr == nil {
					return conn, nil
				}
				lastErr = dialErr
			}
			return nil, lastErr
		},
	}

	return &http.Client{
		Timeout:   timeout,
		Transport: &safeRoundTripper{cfg: cfg, base: transport},
		CheckRedirect: func(req *http.Request, via []*http.Request) error {
			return http.ErrUseLastResponse
		},
	}
}

func minDur(a, b time.Duration) time.Duration {
	if a < b {
		return a
	}
	return b
}
