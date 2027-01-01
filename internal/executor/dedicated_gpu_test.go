package executor

import (
	"testing"

	"gdac/internal/control"
	"gdac/internal/runtime"
)

func TestSessionUsesCommittedDevices(t *testing.T) {
	s := runtime.Session{GPUs: []string{"first", "second"}}
	j := &control.Job{Attempts: []*control.Attempt{{GPUs: s.GPUs}}}
	if err := validateAllocation(j, s); err != nil {
		t.Fatal(err)
	}
	for _, devices := range [][]string{nil, {"first"}, {"first", "other"}, {"second", "first"}} {
		j.Latest().GPUs = devices
		if validateAllocation(j, s) == nil {
			t.Fatal(devices)
		}
	}
	j.Latest().GPUs = nil
	if err := validateAllocation(j, runtime.Session{}); err != nil {
		t.Fatal(err)
	}
}
