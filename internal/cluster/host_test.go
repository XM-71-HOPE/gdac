package cluster

import (
	"strings"
	"testing"
)

func TestHostSyntax(t *testing.T) {
	for _, host := range []string{"127.0.0.1", "::1", "2001:db8::1", "desk", "Fedobook.local", "node-01.vpn.test", "xn--bcher-kva.example"} {
		if !ValidHost(host) {
			t.Errorf("rejected %q", host)
		}
	}
	for _, host := range []string{"", "0.0.0.0", "::", "::ffff:0.0.0.0", "224.0.0.1", "255.255.255.255", "fe80::1%eth0", "[::1]", "127.0.0.1:9870", "Host:123", "999.0.0.1", "127.1", "https://desk", "desk/user", "user@desk", "*.test", "-desk", "desk-", "a..b", "desk?abc", "desk#", "desk\n", strings.Repeat("x", 64) + ".local"} {
		if ValidHost(host) {
			t.Errorf("accepted %q", host)
		}
	}
}
