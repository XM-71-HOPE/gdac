package main

import (
	"bytes"
	"encoding/json"
	"strings"
	"testing"

	"gdac/internal/api"
	"gdac/internal/domain"
	"gdac/internal/scheduler"
)

func TestJobPSS(t *testing.T) {
	for _, tc := range []struct {
		u      scheduler.Usage
		want   string
		status string
	}{
		{scheduler.Usage{RAMStatus: scheduler.RAMComplete}, "0 B", "complete"},
		{scheduler.Usage{RAMStatus: scheduler.RAMComplete, RAM: domain.GiB}, "1 GiB", "complete"},
		{scheduler.Usage{RAMStatus: scheduler.RAMUnknown}, "unknown", "unknown"},
		{scheduler.Usage{RAMStatus: scheduler.RAMPartial, RAMLowerBound: 4 * domain.MiB}, ">= 4 MiB (partial)", "partial"},
		{scheduler.Usage{}, "unknown", "unknown"},
		{scheduler.Usage{RAM: domain.MiB}, ">= 1 MiB (partial)", "partial"},
	} {
		d := dashboardFixture()
		j := d.view.Jobs["a"]
		tc.u.VRAM = map[string]domain.Bytes{"gpu-a": 2 * domain.GiB}
		n := d.view.Fleet["box"]
		n.Hardware.Measured = map[string]scheduler.Usage{"attempt": tc.u}
		d.view.Fleet["box"] = n
		var b bytes.Buffer
		(&report{Writer: &b, width: 100}).job(d.view, j)
		s := detailSheet{d: &d, width: 80}
		s.job(j)
		for _, output := range []string{b.String(), strings.Join(s.lines, "\n")} {
			line := ""
			for row := range strings.SplitSeq(output, "\n") {
				if strings.Contains(row, "RAM (PSS)") {
					line = row
				}
			}
			if !strings.Contains(line, tc.want) {
				t.Fatal(tc.want, output)
			}
		}
		blob, err := json.Marshal(observedJob(d.view, j))
		var result struct {
			Measured *scheduler.Usage `json:"measured"`
		}
		if err != nil || json.Unmarshal(blob, &result) != nil || result.Measured == nil || result.Measured.RAMStatus != tc.status || result.Measured.VRAM["gpu-a"] != 2*domain.GiB {
			t.Fatal(err, string(blob))
		}
	}
}

func TestJobPSSRejectsStale(t *testing.T) {
	d := dashboardFixture()
	j := d.view.Jobs["a"]
	n := d.view.Fleet["box"]
	n.Hardware.Measured = map[string]scheduler.Usage{"old": {RAMStatus: scheduler.RAMComplete, RAM: domain.GiB}}
	d.view.Fleet["box"] = n
	if jobPSS(d.view, j) != "unknown" {
		t.Fatal("used a previous attempt")
	}
	j.Latest().ID = "old"
	if jobPSS(d.view, j) != "1 GiB" {
		t.Fatal("missing verified sample")
	}
	d.view.Health["box"] = api.NodeHealth{Presence: "offline"}
	if jobPSS(d.view, j) != "unknown" {
		t.Fatal("used offline measurement")
	}
	j.Latest().Released = true
	if observedJob(d.view, j).Measured != nil || jobPSS(d.view, j) != "" {
		t.Fatal("released attempt still reported live")
	}
}
