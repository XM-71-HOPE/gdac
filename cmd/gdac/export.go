package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"maps"
	"slices"
	"strings"

	"gdac/internal/api"
	"gdac/internal/control"
	"gdac/internal/domain"
	"gdac/internal/packages"
)

func (o commonOptions) export(ctx context.Context, c *api.Client, args []string, out io.Writer) error {
	var path, source string
	var operands []string
	for i := 1; i < len(args); i++ {
		arg, value, inline := strings.Cut(args[i], "=")
		if !strings.HasPrefix(arg, "-") {
			operands = append(operands, args[i])
			continue
		}
		var dst *string
		switch {
		case arg == "--path":
			dst = &path
		case arg == "--node" && args[0] == "package-export":
			dst = &source
		default:
			return fmt.Errorf("unexpected option %q", arg)
		}
		if !inline {
			i++
			if i >= len(args) {
				return fmt.Errorf("missing %s value", arg)
			}
			value = args[i]
		}
		if err := oneOption(dst)(value); err != nil {
			return err
		}
	}
	if len(operands) != 2 || path != "" && !domain.OutputPath(path) {
		return errors.New("expected a job or package, a new directory and optionally --path SUBDIR")
	}
	key, dest := operands[0], operands[1]
	var st api.Status
	if err := c.Call(ctx, o.via, "/v1/status", nil, &st); err != nil {
		return err
	}
	receipt := map[string]string{"directory": dest}
	if args[0] == "job-export" {
		j, err := control.ResolveJob(st.Jobs, key)
		if err != nil {
			return err
		}
		if j.Latest() == nil {
			return errors.New("no job output")
		}
		if err := c.ExportJob(ctx, j.Latest().Node, j.ID, path, dest); err != nil {
			return err
		}
		receipt["job_id"] = j.ID
	} else {
		if _, _, err := packages.ParseRef(key); err != nil {
			return err
		}
		var cat control.Catalog
		if err := c.Call(ctx, o.via, "/v1/storage", api.StorageAction{Kind: "storage", Ref: key}, &cat); err != nil {
			return err
		}
		v := cat.Versions[key]
		if v == nil {
			return errors.New("unknown package version")
		}
		var node string
		for _, id := range slices.Sorted(maps.Keys(v.Replicas)) {
			rep := v.Replicas[id]
			if (source == "" || source == id) && rep.Invalid == "" && rep.Availability != "unavailable" && st.Health[id].Presence == "online" {
				node = id
				break
			}
		}
		if node == "" {
			return errors.New("no matching online replica")
		}
		if err := c.ExportPackage(ctx, node, st.Members[node].API, key, v.Digest, path, dest); err != nil {
			return err
		}
		receipt["package"], receipt["node"], receipt["digest"] = key, node, v.Digest
	}
	if path != "" {
		receipt["path"] = path
	}
	if o.json {
		return printJSON(out, receipt)
	}
	fmt.Fprintf(out, "Exported %s to %s\n", clean(key), clean(dest))
	return nil
}
