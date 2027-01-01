package scheduler

import (
	"encoding/json"

	"gdac/internal/domain"
)

const (
	RAMComplete = "complete"
	RAMPartial  = "partial"
	RAMUnknown  = "unknown"
)

type Usage struct {
	CPUOnly int                     `json:"cpu_only_jobs,omitempty"`
	RAM     domain.Bytes            `json:"ram"`
	VRAM    map[string]domain.Bytes `json:"vram"`

	// Only attempt observations have a status. Old observations used RAM
	// for the sum of readable processes without recording completeness.
	RAMStatus     string       `json:"ram_status,omitempty"`
	RAMLowerBound domain.Bytes `json:"ram_lower_bound,omitempty"`
}

// Preserve numeric zero for verified samples, legacy data, node totals and
// plan peaks. Do not publish a partial sum or a placeholder as the total.
func (u Usage) MarshalJSON() ([]byte, error) {
	type wire Usage
	if (u.RAMStatus == RAMPartial || u.RAMStatus == RAMUnknown) && u.RAM == 0 {
		return json.Marshal(struct {
			wire
			RAM *domain.Bytes `json:"ram,omitempty"`
		}{wire: wire(u)})
	}
	return json.Marshal(wire(u))
}

func (u Usage) validRAM() bool {
	switch u.RAMStatus {
	case "", RAMComplete:
		return u.RAM >= 0 && u.RAMLowerBound == 0
	case RAMPartial:
		return u.RAM == 0 && u.RAMLowerBound > 0
	case RAMUnknown:
		return u.RAM == 0 && u.RAMLowerBound == 0
	}
	return false
}

// The same verified bytes must be used for normalization and peak weight.
// Any unattributed pressure stays in the inclusive node sample.
func (u Usage) attributedRAM() domain.Bytes {
	return max(u.RAM, u.RAMLowerBound)
}
