package api

import (
	"context"
	"net"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"gdac/internal/config"
	"gdac/internal/identity"
)

// Even a gateway that accepts TCP but never responds cannot monopolize
// successive worker polls. The next deadline belongs to a different server.
func TestWorkerSwitchesGatewaysAfterTimeout(t *testing.T) {
	if testing.Short() {
		t.Skip("uses loopback")
	}
	ca, err := identity.NewAuthority("worker test")
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	if _, err = ca.Issue(dir+"/api", "node-rented", "127.0.0.1"); err != nil {
		t.Fatal(err)
	}
	files, err := ca.Issue(dir+"/healthy", "node-b", "127.0.0.1")
	if err != nil {
		t.Fatal(err)
	}
	stall, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer stall.Close()
	ok := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.TLS.PeerCertificates[0].Subject.CommonName != "node-rented" {
			t.Error("wrong client")
		}
		_, _ = w.Write([]byte("true"))
	}))
	ok.TLS, err = files.TLS()
	if err != nil {
		t.Fatal(err)
	}
	ok.StartTLS()
	defer ok.Close()
	c, err := WorkerClient(dir, config.Node{Endpoints: map[string]string{"a": "https://" + stall.Addr().String(), "b": ok.URL}})
	if err != nil {
		t.Fatal(err)
	}
	var answer bool
	poll := func(d time.Duration) error {
		ctx, cancel := context.WithTimeout(t.Context(), d)
		defer cancel()
		return c.Call(ctx, "", "/v1/worker/poll", struct{}{}, &answer)
	}
	if poll(200*time.Millisecond) == nil {
		t.Fatal("expected first endpoint to time out")
	}
	if err = poll(2 * time.Second); err != nil || !answer {
		t.Fatal("failed to rotate", err)
	}
}
