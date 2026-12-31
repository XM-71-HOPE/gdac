// Package domain defines values shared by the planner, node and clients.
package domain

import (
	"bytes"
	"cmp"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"strconv"
	"strings"
)

// Bytes is an integral memory quantity. Bare JSON numbers are bytes.
type Bytes int64

const (
	KiB Bytes = 1024
	MiB       = 1024 * KiB
	GiB       = 1024 * MiB
	TiB       = 1024 * GiB
)

var units = []struct {
	name  string
	scale Bytes
}{{"TiB", TiB}, {"GiB", GiB}, {"MiB", MiB}, {"KiB", KiB}, {"B", 1}}

func (b Bytes) String() string {
	for _, u := range units {
		if b > 0 && b%u.scale == 0 {
			return fmt.Sprintf("%d %s", b/u.scale, u.name)
		}
	}
	return fmt.Sprintf("%d B", b)
}

func (b *Bytes) UnmarshalText(data []byte) error {
	s := strings.TrimSpace(string(data))
	mult := Bytes(1)
	for _, u := range units {
		if rest, ok := strings.CutSuffix(s, u.name); ok {
			s, mult = strings.TrimSpace(rest), u.scale
			break
		}
	}
	n, err := strconv.ParseUint(s, 10, 63)
	if err != nil || n > math.MaxInt64/uint64(mult) {
		return fmt.Errorf("invalid memory quantity %q (use bytes or e.g. 12 GiB)", data)
	}
	*b = Bytes(n) * mult
	return nil
}

func scalar(data []byte, parse func([]byte) error) error {
	if len(data) > 0 && data[0] == '"' {
		var s string
		if err := json.Unmarshal(data, &s); err != nil {
			return err
		}
		return parse([]byte(s))
	}
	return parse(data)
}

func (b *Bytes) UnmarshalJSON(data []byte) error { return scalar(data, b.UnmarshalText) }

// Priority reserves the extremes for the symbolic priorities min and max.
type Priority int64

const (
	Min Priority = math.MinInt64
	Max Priority = math.MaxInt64
)

func (p *Priority) UnmarshalText(data []byte) error {
	switch string(data) {
	case "min":
		*p = Min
	case "max":
		*p = Max
	default:
		n, err := strconv.ParseInt(string(data), 10, 64)
		if err != nil || Priority(n) == Min || Priority(n) == Max {
			return fmt.Errorf("invalid priority %q", data)
		}
		*p = Priority(n)
	}
	return nil
}

func (p *Priority) UnmarshalJSON(data []byte) error { return scalar(data, p.UnmarshalText) }
func (p Priority) MarshalJSON() ([]byte, error) {
	switch p {
	case Max:
		return []byte(`"max"`), nil
	case Min:
		return []byte(`"min"`), nil
	}
	return strconv.AppendInt(nil, int64(p), 10), nil
}

type Rank struct {
	Priority Priority `json:"priority"`
	Sequence uint64   `json:"enqueue_seq"`
}

func (r Rank) Compare(other Rank) int {
	return cmp.Or(cmp.Compare(other.Priority, r.Priority), cmp.Compare(r.Sequence, other.Sequence))
}

type GPU struct {
	Utilization *int     `json:"utilization,omitempty"` // observation only
	UUID        string   `json:"uuid"`
	Name        string   `json:"name,omitempty"`
	Vendor      string   `json:"vendor,omitempty"`
	Model       string   `json:"model,omitempty"`
	Labels      []string `json:"labels,omitempty"`
	VRAM        Bytes    `json:"vram"`
}

type NodeMatch struct {
	ID     string   `json:"id,omitempty"`
	Labels []string `json:"labels,omitempty"`
}

type GPUMatch struct {
	Vendor string   `json:"vendor,omitempty"`
	Model  string   `json:"model,omitempty"`
	Labels []string `json:"labels,omitempty"`
}

type Preference struct {
	Node NodeMatch `json:"node,omitempty"`
	GPU  GPUMatch  `json:"gpu,omitempty"`
}

type GPUCount int

const All GPUCount = -1

func (c *GPUCount) UnmarshalText(data []byte) error {
	if bytes.Equal(data, []byte("all")) {
		*c = All
		return nil
	}
	n, err := strconv.ParseUint(string(data), 10, 31)
	if err != nil || n == 0 {
		return errors.New("GPU count must be a positive integer or \"all\"")
	}
	*c = GPUCount(n)
	return nil
}
func (c *GPUCount) UnmarshalJSON(data []byte) error { return scalar(data, c.UnmarshalText) }
func (c GPUCount) MarshalJSON() ([]byte, error) {
	if c == All {
		return []byte(`"all"`), nil
	}
	return strconv.AppendInt(nil, int64(c), 10), nil
}

type Exclusive string

const (
	Shared        Exclusive = "none"
	ExclusiveGPU  Exclusive = "gpu"
	ExclusiveNode Exclusive = "node"
)

func (e Exclusive) Valid() bool {
	return e == "" || e == Shared || e == ExclusiveGPU || e == ExclusiveNode
}

type GPURequest struct {
	GPUMatch
	SameAs    string    `json:"same_as,omitempty"`
	Count     GPUCount  `json:"count,omitempty"`
	Cards     []string  `json:"cards,omitempty"`
	VRAM      Bytes     `json:"vram"`
	SameModel bool      `json:"same_model,omitempty"`
	Exclusive Exclusive `json:"exclusive,omitempty"`
}

type Requirements struct {
	Node      NodeMatch  `json:"node,omitempty"`
	RAM       Bytes      `json:"ram"`
	GPU       GPURequest `json:"gpu,omitzero"`
	Exclusive Exclusive  `json:"exclusive,omitempty"`
}

// Only omission means CPU-only. An explicitly empty or malformed table
// must not silently turn a training job into a CPU job.
func (g GPURequest) IsZero() bool {
	return g.VRAM == 0 && g.Cards == nil && g.Count == 0 && g.SameAs == "" && !g.SameModel && g.Exclusive == "" && g.Model == "" && g.Vendor == "" && g.Labels == nil
}

func (g *GPURequest) UnmarshalJSON(data []byte) error {
	type fields GPURequest
	d := json.NewDecoder(bytes.NewReader(data))
	d.DisallowUnknownFields()
	// Distinguish omission from an explicitly empty or null reference.
	var v struct {
		fields
		Reference json.RawMessage `json:"same_as"`
	}
	if err := d.Decode(&v); err != nil {
		return err
	}
	if v.Reference != nil {
		if err := json.Unmarshal(v.Reference, &v.SameAs); err != nil || v.SameAs == "" {
			return errors.New("same_as requires a job reference or self")
		}
	}
	if v.VRAM <= 0 {
		return errors.New("RAM and per-card VRAM must be positive")
	}
	*g = GPURequest(v.fields)
	return nil
}

func (r Requirements) Scope() Exclusive {
	if r.Exclusive != "" {
		return r.Exclusive
	}
	return r.GPU.Exclusive
}

func (r Requirements) Validate() error {
	g := r.GPU
	if r.RAM <= 0 || (!g.IsZero() && g.VRAM <= 0) {
		return errors.New("RAM and per-card VRAM must be positive")
	}
	if !r.Exclusive.Valid() || r.Exclusive != "" && g.Exclusive != "" && r.Exclusive != g.Exclusive {
		return errors.New("invalid or conflicting exclusive settings")
	}
	if g.IsZero() && r.Scope() == ExclusiveGPU {
		return errors.New("GPU exclusivity requires a GPU request")
	}
	if !g.Exclusive.Valid() {
		return fmt.Errorf("unknown exclusivity %q", g.Exclusive)
	}
	if g.Count < All {
		return errors.New("invalid GPU count")
	}
	if ref := g.SameAs; ref != "" {
		if ref[0] == '@' || ref[0] == '#' {
			ref = ref[1:]
		}
		if !ValidJobName(ref) {
			return errors.New("invalid same_as job reference")
		}
	}
	if g.Cards != nil && (len(g.Cards) == 0 || g.Count != 0) {
		return errors.New("cards must be nonempty and cannot be combined with count")
	}
	seen := map[string]bool{}
	for _, name := range g.Cards {
		if strings.TrimSpace(name) == "" || seen[name] {
			return fmt.Errorf("empty or repeated GPU name %q", name)
		}
		seen[name] = true
	}
	for _, name := range []string{g.Vendor, g.Model} {
		if name != "" && strings.TrimSpace(name) == "" {
			return errors.New("blank GPU vendor or model")
		}
	}
	return nil
}
