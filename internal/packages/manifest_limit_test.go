package packages

import (
	"encoding/json"
	"errors"
	"testing"
)

func TestCanonicalManifestLimit(t *testing.T) {
	for _, delta := range []int{-1, 0, 1} {
		err := checkManifestSize(MaxManifestBytes+delta, MaxManifestBytes)
		if (delta > 0) != errors.Is(err, ErrManifestTooLarge) {
			t.Fatal(delta, err)
		}
	}
	m := Manifest{{Path: "data&<train>", Dir: true}}
	body, err := json.Marshal(m)
	if err != nil {
		t.Fatal(err)
	}
	want, _, err := m.IdentifyForRegistration()
	if err != nil || MaxManifestBytes != 128<<20 {
		t.Fatal(err)
	}
	for _, n := range []int{len(body), len(body) + 1} {
		if got, _, err := m.identify(n); err != nil || got != want {
			t.Fatal(n, err)
		}
	}
	if _, _, err := m.identify(len(body) - 1); !errors.Is(err, ErrManifestTooLarge) {
		t.Fatal(err)
	}
}
