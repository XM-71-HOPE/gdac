package main

import (
	"bufio"
	"bytes"
	"context"
	_ "embed"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"

	"gdac/internal/api"
	"gdac/internal/control"
	"gdac/internal/domain"
	"gdac/internal/packages"
	"github.com/pelletier/go-toml/v2"
	"golang.org/x/sys/unix"
)

//go:embed job.toml
var starter string

const maxDraft = 256 << 10

func editorArgs() ([]string, error) {
	for _, key := range []string{"GDAC_EDITOR", "VISUAL", "EDITOR"} {
		if value := strings.TrimSpace(os.Getenv(key)); value != "" {
			args, err := splitWords(value)
			if err != nil || len(args) == 0 || args[0] == "" {
				return nil, fmt.Errorf("invalid editor command in %s", key)
			}
			return args, nil
		}
	}
	return []string{"vi"}, nil
}

// Only the operator's editor setting is executable. A private directory
// accommodates editors that save by renaming a sibling over the draft.
func editTOML(ctx context.Context, data []byte) ([]byte, error) {
	args, err := editorArgs()
	if err != nil {
		return nil, err
	}
	dir, err := os.MkdirTemp("", "gdac-edit-*")
	if err != nil {
		return nil, err
	}
	defer os.RemoveAll(dir)
	path, err := filepath.Abs(filepath.Join(dir, "job.toml"))
	if err != nil {
		return nil, err
	}
	if err := os.WriteFile(path, data, 0600); err != nil {
		return nil, err
	}
	cmd := exec.CommandContext(ctx, args[0], append(args[1:], path)...)
	cmd.Stdin, cmd.Stdout, cmd.Stderr = os.Stdin, os.Stdout, os.Stderr
	if err := cmd.Run(); err != nil {
		return nil, fmt.Errorf("editor: %w", err)
	}
	return packages.ReadSmall(filepath.Dir(path), "job.toml", maxDraft)
}

// An empty target means a new job. A template editor keeps the exact bytes
// it opened to detect another writer while the terminal was handed off.
type jobDraft struct {
	data, original []byte
	target         string
	spec           domain.Spec
	invalid        error
	preview        string
	wantEdit       bool
}

func (b *jobDraft) load(data []byte) {
	b.data = data
	b.preview = strings.TrimSpace(string(data))
	b.spec, b.invalid = domain.ParseSpec(data)
	if b.invalid == nil {
		// Render the parsed fields, excluding documentation without
		// accidentally stripping lines inside multi-line shell scripts.
		if encoded, err := specTOML(b.spec); err == nil {
			b.preview = strings.TrimSpace(string(encoded))
		}
	}
	var syntax *toml.DecodeError
	if errors.As(b.invalid, &syntax) {
		row, col := syntax.Position()
		b.invalid = fmt.Errorf("line %d, column %d: %w", row, col, b.invalid)
	}
}

func (b *jobDraft) editFile(ctx context.Context) error {
	b.wantEdit = false
	data, err := editTOML(ctx, b.data)
	if err != nil {
		return err
	}
	b.load(data)
	return nil
}

// Preserve the same field names, symbolic priorities and GPU count as
// ParseSpec's JSON bridge. Avoid a float64 round trip for large integers.
func jobTOML(j *control.Job) ([]byte, error) {
	s := j.Spec
	s.Priority = j.Priority
	return specTOML(s)
}

func specTOML(s domain.Spec) ([]byte, error) {
	if err := s.Validate(); err != nil {
		return nil, err
	}
	encoded, err := json.Marshal(s)
	if err != nil {
		return nil, err
	}
	dec := json.NewDecoder(bytes.NewReader(encoded))
	dec.UseNumber()
	var doc map[string]any
	if err := dec.Decode(&doc); err != nil {
		return nil, err
	}
	var normalize func(map[string]any)
	normalize = func(table map[string]any) {
		for k, v := range table {
			switch x := v.(type) {
			case map[string]any:
				normalize(x)
				if len(x) == 0 {
					delete(table, k)
				}
			case json.Number:
				table[k], _ = x.Int64()
			}
		}
	}
	normalize(doc)
	req := doc["requires"].(map[string]any)
	req["ram"] = s.Requires.RAM.String()
	req["gpu"].(map[string]any)["vram"] = s.Requires.GPU.VRAM.String()
	return toml.Marshal(doc)
}

func editorCommand(args []string) bool {
	return len(args) > 0 && args[0] == "new" ||
		len(args) > 1 && args[0] == "template" && (args[1] == "new" || args[1] == "edit")
}

type jobLookup func(string) (*control.Job, error)

func draftSource(home, source string) ([]byte, error) {
	if strings.HasPrefix(source, "@") {
		return jobFile(home, source)
	}
	// A FIFO or device in :new must not block the dashboard.
	f, err := os.OpenFile(source, os.O_RDONLY|unix.O_NONBLOCK, 0)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil {
		return nil, err
	}
	if !info.Mode().IsRegular() {
		return nil, errors.New("expected a regular job file")
	}
	return io.ReadAll(io.LimitReader(f, maxDraft+1))
}

func openDraft(home string, args []string, lookup jobLookup) (*jobDraft, error) {
	b := &jobDraft{wantEdit: true}
	data := []byte(starter)
	var err error
	switch {
	case args[0] == "template":
		if len(args) != 3 {
			return nil, errors.New("usage: gdac template new|edit NAME")
		}
		name, err := templateName(args[2])
		if err != nil {
			return nil, err
		}
		b.target = name
		if args[1] == "edit" {
			data, err = jobFile(home, name)
			if err != nil {
				return nil, err
			}
			b.original = data
		} else {
			if err := unusedTemplate(home, name); err != nil {
				return nil, err
			}
			data = []byte(strings.Replace(starter, "name = \"\"", fmt.Sprintf("name = %q", name[1:]), 1))
		}
	case len(args) == 1:
	case len(args) == 3 && args[1] == "--from":
		j, e := lookup(args[2])
		if e != nil {
			return nil, e
		}
		data, err = jobTOML(j)
	case len(args) == 2 && !strings.HasPrefix(args[1], "-"):
		data, err = draftSource(home, args[1])
	default:
		return nil, errors.New("usage: gdac new [FILE | @TEMPLATE | --from JOB]")
	}
	if err != nil {
		return nil, err
	}
	if len(data) > maxDraft {
		return nil, errors.New("draft exceeds 256 KiB")
	}
	b.load(data)
	return b, nil
}

func (o commonOptions) author(ctx context.Context, args []string, in io.Reader, out io.Writer) error {
	lookup := func(ref string) (*control.Job, error) {
		c, err := api.Open(o.dir)
		if err != nil {
			return nil, err
		}
		var st api.Status
		if err := c.Call(ctx, o.node, "/v1/status", nil, &st); err != nil {
			return nil, err
		}
		return control.ResolveJob(st.Jobs, ref)
	}
	if !editorCommand(args) {
		return templateCommand(o.dir, args, o.json, out, lookup)
	}
	if o.fromTUI {
		return errors.New("use :new or :template new|edit NAME without global flags")
	}
	if o.json {
		return errors.New("interactive editing does not support --json")
	}
	b, err := openDraft(o.dir, args, lookup)
	if err != nil {
		return err
	}
	if in == nil {
		in = strings.NewReader("")
	}
	v := terminalReport(out)
	if v == nil {
		v = &report{Writer: out}
	}
	scanner := bufio.NewScanner(in)
	var failure error
	for {
		if b.wantEdit {
			failure = nil
			if err := b.editFile(ctx); err != nil {
				return err
			}
			if b.invalid == nil && b.target != "" {
				failure = writeTemplate(o.dir, b.target, b.data, b.original, out)
				if failure == nil {
					return nil
				}
			}
		}
		// Keep the reason next to the edit prompt, even for long job files.
		switch {
		case b.invalid != nil:
			v.line(0, "31", "Invalid draft: "+b.invalid.Error())
			fmt.Fprint(out, "[e] Edit again  [q] Discard > ")
		case failure != nil:
			v.line(0, "31", failure.Error())
			fmt.Fprint(out, "[e] Edit again  ")
			if b.target == "" {
				fmt.Fprint(out, "[s] Submit  ")
			}
			fmt.Fprint(out, "[t] Save as template  [q] Discard > ")
		default:
			v.heading("Job preview")
			for line := range strings.SplitSeq(b.preview, "\n") {
				if strings.HasPrefix(line, "[") {
					fmt.Fprintln(out, v.style("1", safeText(line)))
				} else {
					fmt.Fprintln(out, safeText(line))
				}
			}
			fmt.Fprint(out, "[s] Submit  [e] Edit  [t] Save as template  [q] Discard > ")
		}
		if !scanner.Scan() {
			if err := scanner.Err(); err != nil {
				return err
			}
			if failure != nil {
				return failure
			}
			if b.invalid != nil {
				return b.invalid
			}
			return errors.New("draft discarded without confirmation")
		}
		switch strings.TrimSpace(scanner.Text()) {
		case "e":
			b.wantEdit = true
		case "q", "\x1b":
			fmt.Fprintln(out, "Draft discarded")
			return nil
		case "t":
			if b.invalid == nil {
				fmt.Fprint(out, "Template name > ")
				if scanner.Scan() {
					failure = writeTemplate(o.dir, scanner.Text(), b.data, nil, out)
					if failure == nil {
						return nil
					}
				}
			}
		case "s":
			if b.invalid == nil && b.target == "" {
				c, err := api.Open(o.dir)
				if err == nil {
					err = o.action(ctx, c, control.Action{Kind: "submit", RequestID: o.request, Spec: &b.spec}, out)
				}
				if err == nil {
					return nil
				}
				failure = err
			}
		}
	}
}
