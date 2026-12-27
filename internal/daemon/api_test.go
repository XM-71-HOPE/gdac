package daemon

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"gdac/internal/control"
)

func TestDescriptionRequests(t *testing.T) {
	decode := func(body string, want int) control.Action {
		t.Helper()
		w := httptest.NewRecorder()
		r := httptest.NewRequest(http.MethodPost, "/v1/actions", strings.NewReader(body))
		var a control.Action
		ok := readJSON(w, r, &a)
		if ok != (want == http.StatusOK) || w.Code != want {
			t.Fatalf("decode returned %t, status %d, body %q", ok, w.Code, w.Body.String())
		}
		return a
	}
	a := decode(`{"kind":"submit","spec":{"description":"实验\n1"}}`, http.StatusOK)
	if a.Spec == nil || a.Spec.Description != "实验\n1" {
		t.Fatal("missing job description", a.Spec)
	}
	a = decode(`{"kind":"describe","description":"new\ttext"}`, http.StatusOK)
	if a.Description != "new\ttext" {
		t.Fatal("missing action description", a)
	}
	for _, body := range []string{
		`{"kind":"describe","description":"` + "\xff" + `"}`,
		`{"kind":"submit","spec":{"description":"` + "\xff" + `"}}`,
		`{"kind":"describe","descripton":"typo"}`,
		`{"kind":"describe","description":""} {}`,
		`{"kind":"describe","description":""}` + strings.Repeat(" ", 256<<10),
	} {
		decode(body, http.StatusBadRequest)
	}
}
