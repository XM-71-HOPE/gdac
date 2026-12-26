package main

import (
	"fmt"
	"maps"
	"slices"
	"strings"

	"gdac/internal/api"
	"gdac/internal/control"
	"gdac/internal/domain"
)

func (r *report) catalog(c control.Catalog) {
	var replicas, transfers []reportRow
	for _, ref := range slices.Sorted(maps.Keys(c.Versions)) {
		v := c.Versions[ref]
		for _, id := range slices.Sorted(maps.Keys(v.Replicas)) {
			rep := v.Replicas[id]
			var flags []string
			if rep.Pinned {
				flags = append(flags, "pinned")
			}
			if c.NoAuto[v.Name] {
				flags = append(flags, "manual only")
			}
			if _, ok := c.Pruning[v.Digest]; ok {
				flags = append(flags, "cleanup pending")
			}
			if rep.Invalid != "" {
				flags = append(flags, "invalid")
			}
			item := row(ref, id, domain.Bytes(v.Size).String(), rep.Origin, strings.Join(flags, ", "))
			item.note = rep.Invalid
			replicas = append(replicas, item)
		}
	}
	r.heading("Package replicas")
	if len(replicas) == 0 {
		r.line(2, "", "No matching replicas.")
	}
	r.table([]string{"Package", "Node", "Size", "Origin", "Flags"}, replicas, true)
	for _, id := range slices.Sorted(maps.Keys(c.Transfers)) {
		t := c.Transfers[id]
		state := "pending"
		if t.Done {
			state = "done"
		}
		if t.Error != "" {
			state = "failed"
		}
		item := row(id, t.Ref, t.Source, t.Target, state)
		item.note = t.Error
		transfers = append(transfers, item)
	}
	if len(transfers) > 0 {
		fmt.Fprintln(r)
		r.heading("Transfers")
		r.table([]string{"Transfer", "Package", "From", "To", "State"}, transfers, true)
	}
}

func (r *report) storageResult(a api.StorageAction, value any) {
	switch result := value.(type) {
	case *control.Catalog:
		r.catalog(*result)
	case *[]api.Cleanup:
		title := "Replica cleanup"
		if a.Kind == "gc" {
			title = "Instance cleanup"
		}
		if !a.Apply {
			title += " preview"
		}
		r.heading(title)
		var rows []reportRow
		for _, item := range *result {
			rows = append(rows, row(item.Ref, domain.Bytes(item.Bytes).String(), item.Reason))
		}
		if len(rows) == 0 {
			r.line(2, "", "No matching items.")
		}
		r.table([]string{"Item", "Size", "Result"}, rows, true)
		if !a.Apply {
			r.hint("dry run only, no files removed")
		}
	case *control.Transfer:
		if result.Error != "" {
			r.line(0, "31", "Transfer failed · "+result.Error)
		} else if result.Done {
			r.line(0, "32", a.Ref+" is already available on "+a.Target)
		} else {
			r.heading("Transfer requested")
			r.fields([2]string{"ID", result.ID}, [2]string{"Package", result.Ref}, [2]string{"From", result.Source}, [2]string{"To", result.Target})
		}
	case *control.Version:
		verb := map[string]string{"import": "Imported", "link": "Linked", "unlink": "Unlinked"}[a.Kind]
		r.heading(verb + " " + a.Ref)
		r.fields([2]string{"Path", a.Path}, [2]string{"Size", domain.Bytes(result.Size).String()})
	case *control.Replica:
		if a.Kind == "pin" {
			r.line(0, "", a.Ref+"  Pinned "+onOff(result.Pinned))
		} else if result.Invalid != "" {
			r.line(0, "31", "Verification failed for "+a.Ref+" · "+result.Invalid)
		} else {
			r.line(0, "32", "Verified "+a.Ref)
		}
	case *bool:
		name, _, _ := strings.Cut(a.Ref, "@")
		r.line(0, "", name+"  Auto-transfer "+onOff(*result))
	}
}
