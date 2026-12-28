package api

import (
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"

	"gdac/internal/config"
	"gdac/internal/diagnostic"
	"gdac/internal/identity"
)

// A request can reach a server without its response reaching the client.
// An uncertain write must not be retried on a different endpoint.
func TestLostWriteResponse(t *testing.T) {
	if testing.Short() {
		t.Skip("uses loopback")
	}
	ca, err := identity.NewAuthority("diagnostic test")
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	keys, err := ca.Issue(dir+"/client", "client-a", "127.0.0.1")
	if err != nil {
		t.Fatal(err)
	}
	c := Client{keys: keys, cfg: config.Client{Default: "a", Endpoints: map[string]string{}}}
	var calls atomic.Int32
	for _, id := range []string{"a", "b"} {
		files, err := ca.Issue(dir+"/"+id, "node-"+id, "127.0.0.1")
		if err != nil {
			t.Fatal(err)
		}
		srv := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			calls.Add(1)
			if id == "a" {
				panic(http.ErrAbortHandler)
			}
			_, _ = w.Write([]byte("true"))
		}))
		srv.TLS, err = files.TLS()
		if err != nil {
			t.Fatal(err)
		}
		srv.StartTLS()
		defer srv.Close()
		c.cfg.Endpoints[id] = srv.URL
	}
	err = c.Call(t.Context(), "", "/v1/actions", struct{}{}, new(bool))
	if diagnostic.Code(err, "") != "result_unknown" || calls.Load() != 1 {
		t.Fatal(err, calls.Load())
	}
	if err := c.Call(t.Context(), "", CheckDetails, struct{}{}, new(bool)); err != nil || calls.Load() != 3 {
		t.Fatal("read-only failover", err, calls.Load())
	}
}
