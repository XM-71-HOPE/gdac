// Package resources takes node-local measurements. No system query is made
// by the pure scheduler. Missing data cannot authorize a dispatch.
package resources

import (
	"context"
	"encoding/csv"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"os/exec"
	"slices"
	"strconv"
	"strings"

	"gdac/internal/domain"
	"gdac/internal/scheduler"
)

func memory(data string) (domain.Bytes, domain.Bytes, error) {
	var total, avail domain.Bytes
	for line := range strings.SplitSeq(data, "\n") {
		f := strings.Fields(line)
		if len(f) != 3 || f[2] != "kB" {
			continue
		}
		n, err := strconv.ParseUint(f[1], 10, 50)
		if err != nil {
			continue
		}
		switch f[0] {
		case "MemTotal:":
			total = domain.Bytes(n) * domain.KiB
		case "MemAvailable:":
			avail = domain.Bytes(n) * domain.KiB
		}
	}
	if total <= 0 || avail <= 0 || avail > total {
		return 0, 0, errors.New("unverified host memory")
	}
	return total, avail, nil
}

func parseCards(data string) ([]domain.GPU, map[string]domain.Bytes, error) {
	r := csv.NewReader(strings.NewReader(data))
	r.TrimLeadingSpace = true
	r.FieldsPerRecord = -1
	var cards []domain.GPU
	used := map[string]domain.Bytes{}
	for {
		row, err := r.Read()
		if err == io.EOF {
			break
		}
		if err != nil {
			return nil, nil, err
		}
		if len(row) != 4 && len(row) != 5 {
			return nil, nil, errors.New("invalid NVIDIA record")
		}
		uuid, model := row[0], row[1]
		total, err1 := strconv.ParseUint(row[2], 10, 40)
		free, err2 := strconv.ParseUint(row[3], 10, 40)
		_, exists := used[uuid]
		if exists || !strings.HasPrefix(uuid, "GPU-") || model == "" || total == 0 || err1 != nil || err2 != nil || free > total {
			return nil, nil, errors.New("unverified NVIDIA device or memory")
		}
		cards = append(cards, domain.GPU{UUID: uuid, Vendor: "nvidia", Model: model, VRAM: domain.Bytes(total) * domain.MiB})
		if len(row) == 5 {
			if percent, err := strconv.Atoi(row[4]); err == nil && percent >= 0 && percent <= 100 {
				cards[len(cards)-1].Utilization = &percent
			}
		}
		used[uuid] = domain.Bytes(total-free) * domain.MiB
	}
	if len(cards) == 0 {
		return nil, nil, errors.New("no GPU detected")
	}
	return cards, used, nil
}

// Discover uses the driver utility, keeping the daemon and the reaper
// independent of link-time CUDA libraries. Configured IDs restrict enrollment.
func Discover(ctx context.Context, config scheduler.Node) (scheduler.Node, error) {
	return discover(os.DirFS("/"), config, func() ([]byte, error) {
		return exec.CommandContext(ctx, "nvidia-smi", "--query-gpu=uuid,name,memory.total,memory.free,utilization.gpu", "--format=csv,noheader,nounits").Output()
	})
}

func discover(files fs.FS, config scheduler.Node, sampleCards func() ([]byte, error)) (scheduler.Node, error) {
	total, avail, err := effectiveMemory(files)
	if err != nil {
		return config, err
	}
	out, err := sampleCards()
	if err != nil {
		return config, fmt.Errorf("GPU sample failed: %w", err)
	}
	cards, used, err := parseCards(string(out))
	if err != nil {
		return config, err
	}
	config.RAM = total
	// Keep the raw sample inclusive of GDAC's processes. Only the scheduler
	// knows which observations match its current allocation ledger.
	config.External = scheduler.Usage{RAM: total - avail, VRAM: map[string]domain.Bytes{}}
	want := config.GPUs
	config.GPUs = nil
	for _, c := range cards {
		if len(want) > 0 {
			at := slices.IndexFunc(want, func(x domain.GPU) bool { return x.UUID == c.UUID })
			if at < 0 {
				continue
			}
			c.Name, c.Labels = want[at].Name, want[at].Labels
		}
		config.GPUs = append(config.GPUs, c)
		config.External.VRAM[c.UUID] = used[c.UUID]
	}
	if len(want) > 0 && len(config.GPUs) != len(want) {
		return config, errors.New("configured GPU UUID missing")
	}
	return config, nil
}
