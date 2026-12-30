package main

import (
	"context"
	"fmt"
	"io"
	"strings"

	"gdac/internal/api"
	"gdac/internal/cluster"
	"gdac/internal/diagnostic"
	"gdac/internal/domain"
	"gdac/internal/packages"
)

func displaySize(n int64) string {
	for _, unit := range []struct {
		name  string
		scale domain.Bytes
	}{{"TiB", domain.TiB}, {"GiB", domain.GiB}, {"MiB", domain.MiB}, {"KiB", domain.KiB}} {
		if n >= int64(unit.scale) {
			if n%int64(unit.scale) == 0 {
				return domain.Bytes(n).String()
			}
			return fmt.Sprintf("%.2f %s", float64(n)/float64(unit.scale), unit.name)
		}
	}
	return domain.Bytes(n).String()
}

func displayLimit(limit *int64) string {
	if limit == nil || *limit == 0 {
		return "unlimited"
	}
	return displaySize(*limit)
}

func (o commonOptions) storageUsage(ctx context.Context, node string, out io.Writer) error {
	c, err := api.Open(o.dir)
	if err != nil {
		return diagnostic.Wrap("client_not_configured", err)
	}
	var members map[string]cluster.Participant
	if err := c.Call(ctx, o.via, "/v1/network", nil, &members); err != nil {
		return err
	}
	via, err := storageEndpoint(o.via, node, members[node])
	if err != nil {
		return err
	}
	u, err := c.StorageUsage(ctx, via, node)
	if err != nil {
		return err
	}
	if o.json {
		return printJSON(out, u)
	}
	r := terminalReport(out)
	if r == nil {
		r = &report{Writer: out}
	}
	r.storageUsage(u)
	return nil
}

func (r *report) storageUsage(u api.StorageUsage) {
	r.sections(func(r *report) {
		r.heading("Managed storage on " + u.Node)
		r.fields([2]string{"Used", displaySize(u.Used)}, [2]string{"Soft limit", displayLimit(u.Limit)}, [2]string{"Available", displaySize(u.Available)}, [2]string{"Filesystem free", displaySize(u.Free)})
		if u.Over > 0 {
			r.line(2, "33", "Over limit by "+displaySize(u.Over))
		}
	}, func(r *report) {
		r.heading("Usage by category")
		var rows [][2]string
		for _, k := range packages.UsageCategories() {
			rows = append(rows, [2]string{strings.ToUpper(k[:1]) + k[1:], displaySize(u.Breakdown[k])})
		}
		r.fields(rows...)
	})
	r.hint("Logical file sizes. External links and control metadata are excluded.")
}
