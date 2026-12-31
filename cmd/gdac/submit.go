package main

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"io"
	"maps"
	"slices"
	"strings"
	"unicode/utf8"

	"gdac/internal/api"
	"gdac/internal/control"
	"gdac/internal/diagnostic"
	"gdac/internal/domain"

	"github.com/pelletier/go-toml/v2"
)

func (o commonOptions) submitJob(ctx context.Context, args []string, out io.Writer) error {
	j, err := parseJobArguments(args)
	if err != nil {
		return err
	}
	spec, err := j.spec(o.dir, o.request)
	if err != nil {
		return err
	}
	c, err := api.Open(o.dir)
	if err != nil {
		return diagnostic.Wrap("client_not_configured", err)
	}
	a := control.Action{Kind: "submit", RequestID: o.request, Spec: &spec}
	if args[0] == "check" {
		return o.check(ctx, c, a, j.options["--details"] != nil, out)
	}
	return o.sendAction(ctx, c, a, out, j.script != "")
}

// Each path is a field in the Job document. An empty path denotes an
// option with its own merge rules, or an option local to the client.
type jobFlag struct {
	path string
	kind jobFlagKind
}

type jobFlagKind int

const (
	valueFlag jobFlagKind = iota
	listFlag
	repeatFlag
	switchFlag
)

var jobFlags = map[string]jobFlag{
	"--name":           {"name", valueFlag},
	"--description":    {"description", valueFlag},
	"--auto-transfer":  {"auto_transfer", switchFlag},
	"--exclusive":      {"", switchFlag},
	"--exclusive-node": {"", switchFlag},
	"--details":        {"", switchFlag},
	"--publish":        {"", repeatFlag},
	"--require":        {"require", repeatFlag},
	"--when":           {"when", repeatFlag},

	"--ram":                {"requires.ram", valueFlag},
	"--node-id":            {"requires.node.id", valueFlag},
	"--node-labels":        {"requires.node.labels", listFlag},
	"--prefer-node-id":     {"prefers.node.id", valueFlag},
	"--prefer-node-labels": {"prefers.node.labels", listFlag},
	"--vram":               {"requires.gpu.vram", valueFlag},
	"--gpu-count":          {"requires.gpu.count", valueFlag},
	"--gpu-cards":          {"requires.gpu.cards", listFlag},
	"--gpu-vendor":         {"requires.gpu.vendor", valueFlag},
	"--gpu-model":          {"requires.gpu.model", valueFlag},
	"--gpu-labels":         {"requires.gpu.labels", listFlag},
	"--gpu-same-model":     {"requires.gpu.same_model", switchFlag},
	"--gpu-same-as":        {"requires.gpu.same_as", valueFlag},
	"--prefer-gpu-vendor":  {"prefers.gpu.vendor", valueFlag},
	"--prefer-gpu-model":   {"prefers.gpu.model", valueFlag},
	"--prefer-gpu-labels":  {"prefers.gpu.labels", listFlag},
}

type jobArguments struct {
	file, script string
	options      map[string][]string
}

func parseJobArguments(args []string) (jobArguments, error) {
	j := jobArguments{options: make(map[string][]string)}
	check := args[0] == "check"
	args = args[1:]
	// Split before inspecting flags. Even "--help" can be a script.
	if sep := slices.Index(args, "--"); sep >= 0 {
		if len(args) != sep+2 || strings.TrimSpace(args[sep+1]) == "" {
			return j, errors.New("after --, quote the entire non-blank shell script as one argument")
		}
		j.script = args[sep+1]
		if !utf8.ValidString(j.script) || strings.ContainsRune(j.script, 0) {
			return j, errors.New("a shell script must be valid UTF-8 without NUL bytes")
		}
		args = args[:sep]
	}
	seenList := false
	for len(args) > 0 {
		arg := args[0]
		args = args[1:]
		if !strings.HasPrefix(arg, "-") {
			if j.file != "" || j.script != "" || arg == "" {
				return j, errors.New("choose just one source: FILE, @TEMPLATE or -- 'SCRIPT'")
			}
			if seenList {
				return j, errors.New("put FILE or @TEMPLATE before multi-value options")
			}
			j.file = arg
			continue
		}
		key, val, inline := strings.Cut(arg, "=")
		f, ok := jobFlags[key]
		if !ok {
			return j, fmt.Errorf("unknown job option %q", key)
		}
		if key == "--details" && !check {
			return j, errors.New("--details is only for check")
		}
		switch f.kind {
		case switchFlag:
			if inline && (key != "--gpu-same-model" || val != "true" && val != "false") {
				return j, fmt.Errorf("unexpected value for %s", key)
			}
			if !inline {
				val = "true"
			}
			j.options[key] = []string{val}
		case listFlag:
			seenList = true
			var group []string
			if inline {
				group = append(group, val)
			}
			for len(args) > 0 && !strings.HasPrefix(args[0], "-") {
				group = append(group, args[0])
				args = args[1:]
			}
			if len(group) == 0 {
				return j, fmt.Errorf("%s needs at least one value", key)
			}
			for _, v := range group {
				if strings.TrimSpace(v) == "" {
					return j, fmt.Errorf("empty value for %s", key)
				}
			}
			j.options[key] = append(j.options[key], group...)
		default:
			if f.kind == valueFlag && j.options[key] != nil {
				return j, fmt.Errorf("expected one %s value", key)
			}
			if !inline {
				if len(args) == 0 || strings.HasPrefix(args[0], "--") && key != "--name" && key != "--description" {
					return j, fmt.Errorf("%s needs a value", key)
				}
				val, args = args[0], args[1:]
			}
			if key != "--description" && strings.TrimSpace(val) == "" {
				return j, fmt.Errorf("empty value for %s", key)
			}
			j.options[key] = append(j.options[key], val)
		}
	}
	if j.file == "" && j.script == "" {
		return j, errors.New("expected FILE or @TEMPLATE before any multi-value flags, or -- 'SCRIPT'")
	}
	if j.options["--gpu-count"] != nil && j.options["--gpu-cards"] != nil {
		return j, diagnostic.Errorf("conflicting_options", "choose either --gpu-count or --gpu-cards")
	}
	if j.options["--exclusive"] != nil && j.options["--exclusive-node"] != nil {
		return j, diagnostic.Errorf("conflicting_options", "choose either --exclusive or --exclusive-node")
	}
	return j, nil
}

func (j jobArguments) spec(home, request string) (domain.Spec, error) {
	doc := map[string]any{}
	if j.script != "" {
		if j.options["--ram"] == nil {
			return domain.Spec{}, diagnostic.Errorf("invalid_spec", "scripts require --ram, for example --ram 1GiB")
		}
		// Keep arbitrary command text and user-supplied request IDs out
		// of the name. Retries produce the same action fingerprint.
		sum := sha256.Sum256([]byte(request))
		doc["name"] = fmt.Sprintf("script-%x", sum[:6])
		doc["commands"] = map[string]any{"start": j.script}
	} else {
		data, err := jobFile(home, j.file)
		if err != nil {
			return domain.Spec{}, err
		}
		if err := toml.Unmarshal(data, &doc); err != nil {
			return domain.Spec{}, diagnostic.Wrap("invalid_spec", err)
		}
	}
	if err := j.merge(doc); err != nil {
		return domain.Spec{}, diagnostic.Wrap("invalid_spec", err)
	}
	spec, err := domain.SpecFromDocument(doc)
	if err != nil {
		return domain.Spec{}, diagnostic.Wrap("invalid_spec", err)
	}
	return spec, nil
}

// Overlay only the selected fields before strict decoding. For example,
// a file with [requires.gpu] but no vram can be completed by --vram.
func (j jobArguments) merge(doc map[string]any) error {
	for _, key := range slices.Sorted(maps.Keys(j.options)) {
		values := j.options[key]
		f := jobFlags[key]
		switch key {
		case "--details":
			continue
		case "--exclusive", "--exclusive-node":
			req, err := jobTable(doc, "requires")
			if err != nil {
				return err
			}
			req["exclusive"] = domain.ExclusiveGPU
			if key == "--exclusive-node" {
				req["exclusive"] = domain.ExclusiveNode
			}
			if gpu, ok := req["gpu"].(map[string]any); ok {
				delete(gpu, "exclusive")
			}
			continue
		case "--publish":
			pub, err := jobTable(doc, "publish")
			if err != nil {
				return err
			}
			for _, v := range values {
				ref, path, ok := strings.Cut(v, "=")
				if !ok {
					return errors.New("expected --publish NAME@VERSION=SUBDIR")
				}
				if _, dup := pub[ref]; dup {
					return fmt.Errorf("duplicate publication %s", ref)
				}
				pub[ref] = path
			}
			continue
		}
		table := doc
		path := f.path
		for strings.Contains(path, ".") {
			var name string
			name, path, _ = strings.Cut(path, ".")
			var err error
			table, err = jobTable(table, name)
			if err != nil {
				return err
			}
		}
		switch key {
		case "--gpu-count":
			delete(table, "cards")
		case "--gpu-cards":
			delete(table, "count")
		}
		switch f.kind {
		case valueFlag:
			table[path] = values[0]
		case listFlag:
			table[path] = values
		case switchFlag:
			table[path] = values[0] == "true"
		case repeatFlag:
			old, ok := table[path].([]any)
			if !ok && table[path] != nil {
				return fmt.Errorf("%s must be an array", path)
			}
			for _, v := range values {
				old = append(old, v)
			}
			table[path] = old
		}
	}
	return nil
}

func jobTable(doc map[string]any, name string) (map[string]any, error) {
	if v, ok := doc[name]; ok {
		m, ok := v.(map[string]any)
		if !ok {
			return nil, fmt.Errorf("%s must be a table", name)
		}
		return m, nil
	}
	m := map[string]any{}
	doc[name] = m
	return m, nil
}
