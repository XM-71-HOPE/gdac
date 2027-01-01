package runtime

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
)

const syntheticUUID = "GPU-01234567-0000-0000-0000-000000000042"

func TestDedicatedGPUIdleEvidence(t *testing.T) {
	const card = syntheticUUID + ", 1, [N/A]"
	for _, mig := range []string{"[N/A]", "N/A", "Disabled"} {
		if n, err := idleSample(syntheticUUID, syntheticUUID+", 1, "+mig+"\n", "", 1); err != nil || n != 1 {
			t.Fatal(n, err)
		}
	}
	for _, tc := range []struct {
		gpu, apps string
		limit     int
	}{
		{"", "", 1}, {card + "\n" + card, "", 1}, {card, "", 0}, {card, "", 65},
		{card, "warning", 1}, {card, syntheticUUID + ", 567\n", 1},
		{syntheticUUID + ", 1, Enabled", "", 1}, {syntheticUUID + ", 1, unknown", "", 1},
		{syntheticUUID + ", N/A, Disabled", "", 1}, {syntheticUUID + ", 65, Disabled", "", 64},
		{"GPU-11111111-0000-0000-0000-000000000042, 1, Disabled", "", 1},
	} {
		if _, err := idleSample(syntheticUUID, tc.gpu, tc.apps, tc.limit); err == nil {
			t.Errorf("accepted %#v", tc)
		}
	}
	const dev = "/dev/nvidia2"
	if singleCard([]string{dev}, dev) != nil {
		t.Fatal("nonzero minor")
	}
	for _, nodes := range [][]string{nil, {"/dev/nvidia0"}, {dev, "/dev/nvidia3"}} {
		if err := singleCard(nodes, dev); err == nil {
			t.Fatal(nodes)
		}
	}
}

func fixtureGrant() gpuPolicy {
	return gpuPolicy{Version: 1, UUID: syntheticUUID, IdleMiB: 1, CPU: nativePolicy{Node: "worker", Version: 1, AllowUnix: true, IPC: ipcSockets, Pool: uidPool{First: 45101, Last: 45104, Read: 45120}}}
}
func TestDedicatedGPUSealsAndScope(t *testing.T) {
	p := fixtureGrant()
	original := Session{UnixGPU: &p, Unix: &jobIdentity{45101, 45120}, Runtime: "native", Node: "worker", GPUs: []string{syntheticUUID}, IPC: ipcSockets}
	if !original.physicalCandidate() {
		t.Fatal("valid candidate")
	}
	for _, change := range []func(*Session){
		func(s *Session) { s.Node = "other" },
		func(s *Session) { s.Runtime = "venv" },
		func(s *Session) { s.GPUs = nil },
		func(s *Session) { s.GPUs = []string{syntheticUUID, syntheticUUID} },
		func(s *Session) { s.GPUs = []string{"GPU-11111111-0000-0000-0000-000000000042"} },
		func(s *Session) { s.Unix = nil },
		func(s *Session) { s.Unix = &jobIdentity{45100, 45120} },
		func(s *Session) { s.Unix = &jobIdentity{45101, 45122} },
	} {
		s := original
		change(&s)
		if s.physicalCandidate() {
			t.Fatal("invalid candidate", s)
		}
	}
	root := t.TempDir()
	b := Backend{Node: "worker", Root: filepath.Join(root, "work")}
	if err := b.checkSessionGPU(original); err == nil {
		t.Fatal("caller can grant access")
	}
	b.physicalWorker, b.native, b.authorized = true, true, &p
	if err := b.checkSessionGPU(original); err == nil {
		t.Fatal("no durable authorization")
	}
	drift := p
	drift.IdleMiB++
	if err := b.checkGPUGrant(&drift); err == nil {
		t.Fatal("accepted modified grant")
	}
	if err := b.bindGPU(&Instance{NeedsGPU: true, Dedicated: true}, true); err == nil {
		t.Fatal("old CPU instance upgraded")
	}
	if err := b.bindGPU(&Instance{UnixGPU: &p}, true); err == nil {
		t.Fatal("stripped GPU requirement")
	}
	d := t.TempDir()
	i := Instance{ID: "i", Job: "j", Unix: original.Unix, UnixGPU: &p}
	if err := i.save(d); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(filepath.Join(d, "instance"))
	if err != nil {
		t.Fatal(err)
	}
	var restored Instance
	if err := json.Unmarshal(data, &restored); err != nil || restored.checkSeal(d) != nil || restored.UnixGPU == nil || *restored.UnixGPU != p {
		t.Fatal("roundtrip", err)
	}
	restored.UnixGPU.IdleMiB++
	if restored.checkSeal(d) == nil {
		t.Fatal("modified GPU baseline lost its seal")
	}
	restored.UnixGPU = nil
	if restored.checkSeal(d) == nil {
		t.Fatal("stripped GPU binding")
	}
}
