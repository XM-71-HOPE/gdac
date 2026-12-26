package resources

import (
	"testing"

	"gdac/internal/domain"
	"gdac/internal/scheduler"
)

func TestMeasurements(t *testing.T) {
	total, avail, err := memory("MemTotal: 1048576 kB\nMemAvailable: 524288 kB")
	if err != nil || total != domain.GiB || avail != 512*domain.MiB {
		t.Fatal(total, avail, err)
	}
	cards, used, err := parseCards("GPU-1, NVIDIA RTX, 16384, 10240\n")
	if err != nil || len(cards) != 1 || used["GPU-1"] != 6*domain.GiB {
		t.Fatal(cards, used, err)
	}
	for _, record := range []string{"", "GPU-1, NVIDIA RTX, 16384, N/A", "GPU-1, RTX, 1, 2", "cuda:0, NVIDIA, 16, 12"} {
		if _, _, err := parseCards(record); err == nil {
			t.Fatal(record)
		}
	}
}

func TestOnlyAttributeKnownCommands(t *testing.T) {
	u := map[string]scheduler.Usage{}
	attributeCards("GPU-1, 1, 60\nGPU-1, 2, 80\nGPU-1, 4, N/A\nGPU-1, 3, 900\n", map[int]string{1: "a", 2: "a", 4: "b"}, u)
	if len(u) != 1 || u["a"].VRAM["GPU-1"] != 140*domain.MiB {
		t.Fatal(u)
	}
}
