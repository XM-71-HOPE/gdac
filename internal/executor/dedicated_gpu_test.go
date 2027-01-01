package executor

import (
	"encoding/json"
	"gdac/internal/control"
	"gdac/internal/domain"
	"gdac/internal/runtime"
	"testing"
)

func TestExclusiveSessionUsesCommittedDevice(t *testing.T) {
	var s runtime.Session
	if err := json.Unmarshal([]byte(`{"Unix":{"UID":45101,"Read":45120},"UnixGPU":{},"GPUs":["allocated"]}`), &s); err != nil {
		t.Fatal(err)
	}
	j := &control.Job{Attempts: []*control.Attempt{{GPUs: []string{"allocated"}}}}
	for _, scope := range []domain.Exclusive{domain.ExclusiveNode, domain.ExclusiveGPU} {
		j.Spec.Requires.Exclusive = scope
		if err := validateAllocation(j, s); err != nil {
			t.Fatal(err)
		}
	}
	j.Spec.Requires.Exclusive = domain.Shared
	if err := validateAllocation(j, s); err == nil {
		t.Fatal("shared GPU")
	}
	j.Spec.Requires.Exclusive = domain.ExclusiveGPU
	for _, gpus := range [][]string{nil, {"different"}, {"allocated", "other"}} {
		j.Latest().GPUs = gpus
		if err := validateAllocation(j, s); err == nil {
			t.Fatal(gpus)
		}
	}
	if err := validateAllocation(j, runtime.Session{}); err != nil {
		t.Fatal("other backends", err)
	}
}
