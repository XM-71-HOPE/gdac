package cluster

import (
	"fmt"
	"net"
	"net/netip"
	"net/url"
	"strings"
)

// ValidHost accepts a bare unicast address or an ASCII hostname. A Host
// becomes a URL authority and a certificate SAN, never a wildcard or a URL.
func ValidHost(host string) bool {
	if ip, err := netip.ParseAddr(host); err == nil {
		if ip.Zone() != "" {
			return false
		}
		ip = ip.Unmap()
		return !ip.IsUnspecified() && !ip.IsMulticast() && ip.String() != "255.255.255.255"
	}
	if len(host) == 0 || len(host) > 253 || strings.Trim(host, "0123456789.") == "" {
		return false
	}
	for label := range strings.SplitSeq(host, ".") {
		if len(label) == 0 || len(label) > 63 || label[0] == '-' || label[len(label)-1] == '-' {
			return false
		}
		for _, c := range label {
			if !(c >= '0' && c <= '9' || c >= 'A' && c <= 'Z' || c >= 'a' && c <= 'z' || c == '-') {
				return false
			}
		}
	}
	return true
}

// Resolve only the local bind address. Preserve the original hostname in
// advertised URLs, peer membership, outgoing dials and certificate checks.
func ListenIP(host string) (string, error) {
	if !ValidHost(host) {
		return "", fmt.Errorf("invalid local host %q", host)
	}
	addr, err := net.ResolveTCPAddr("tcp", net.JoinHostPort(host, "0"))
	if err != nil {
		return "", fmt.Errorf("resolve local host %q: %w", host, err)
	}
	if !ValidHost(addr.IP.String()) {
		return "", fmt.Errorf("unsafe listen address for %q", host)
	}
	return addr.IP.String(), nil
}

func listenURL(endpoint url.URL, ip string) url.URL {
	endpoint.Host = net.JoinHostPort(ip, endpoint.Port())
	return endpoint
}
