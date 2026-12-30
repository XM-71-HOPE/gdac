package api

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"gdac/internal/config"
	"gdac/internal/identity"
)

func TestRootsRequireExplicitListT84(t *testing.T) {
	if testing.Short() {
		t.Skip("uses loopback")
	}
	ca, err := identity.NewAuthority("roots test")
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	keys, err := ca.Issue(dir+"/client", "cli-desk", "127.0.0.1")
	if err != nil {
		t.Fatal(err)
	}
	server, err := ca.Issue(dir+"/host", "node-desk", "127.0.0.1")
	if err != nil {
		t.Fatal(err)
	}
	for _, body := range []string{`{}`, `{"node":"desk"}`, `{"node":"desk","roots":null}`, `{"node":"other","roots":[]}`, `{"node":"desk","roots":[]}`} {
		srv := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { _, _ = w.Write([]byte(body)) }))
		srv.TLS, err = server.TLS()
		if err != nil {
			t.Fatal(err)
		}
		srv.StartTLS()
		c := Client{keys: keys, cfg: config.Client{Default: "desk", Endpoints: map[string]string{"desk": srv.URL}}}
		got, err := c.PackageRoots(t.Context(), "desk", "desk")
		srv.Close()
		if (err == nil) != (body == `{"node":"desk","roots":[]}`) {
			t.Fatal(body, got, err)
		}
	}
}
