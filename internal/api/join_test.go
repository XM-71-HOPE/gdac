package api

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"

	"gdac/internal/config"
	"gdac/internal/identity"
)

// The hint must affect only the TCP dial. The real listener at 127.0.0.1
// is certified only for the original, unreachable loopback address.
func TestJoinHintT76(t *testing.T) {
	if testing.Short() {
		t.Skip("loopback TLS")
	}
	root := t.TempDir()
	ca, err := identity.NewAuthority("test")
	if err != nil {
		t.Fatal(err)
	}
	keys, err := ca.Issue(root+"/join", "join-one")
	if err != nil {
		t.Fatal(err)
	}
	files, err := ca.Issue(root+"/endpoint", "node-desk", "127.0.0.2")
	if err != nil {
		t.Fatal(err)
	}
	var calls atomic.Int32
	server := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		if r.URL.Path != "/v1/join" || !strings.HasPrefix(r.Host, "127.0.0.2:") || r.TLS.PeerCertificates[0].Subject.CommonName != "join-one" {
			t.Error("unverified or rewritten request")
		}
		http.Error(w, "denied by voter", http.StatusForbidden)
	}))
	server.TLS, err = files.TLS()
	if err != nil {
		t.Fatal(err)
	}
	server.StartTLS()
	defer server.Close()
	address := strings.Replace(server.URL, "127.0.0.1", "127.0.0.2", 1)
	client := &Client{cfg: config.Client{Default: "desk", Endpoints: map[string]string{"desk": address}}, keys: keys}
	call := func() error { return client.Join(t.Context(), "127.0.0.1", config.Claim{}, new(config.Welcome)) }
	if err := call(); err == nil || !strings.Contains(err.Error(), "denied by voter") || calls.Load() != 1 || client.Gateway("desk") != address {
		t.Fatal("did not stop on denial", err)
	}
	client.cfg = config.Client{Default: "other", Endpoints: map[string]string{"other": address}}
	if err := call(); err == nil || calls.Load() != 1 {
		t.Fatal("ignored peer ID", err)
	}
	for _, scheme := range []string{"http", "https"} {
		client.cfg = config.Client{Default: "desk", Endpoints: map[string]string{"desk": fmt.Sprintf("%s://127.0.0.1:%s", scheme, strings.Split(address, ":")[2])}}
		if err := call(); err == nil || calls.Load() != 1 {
			t.Fatal("ignored scheme or SAN", err)
		}
	}
}
