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
	"gdac/internal/cluster"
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
func editBuffer(ctx context.Context, file string, data []byte) ([]byte, error) {
	args, err := editorArgs()
	if err != nil {
		return nil, err
	}
	dir, err := os.MkdirTemp("", "gdac-edit-*")
	if err != nil {
		return nil, err
	}
	defer os.RemoveAll(dir)
	path, err := filepath.Abs(filepath.Join(dir, file))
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
	return packages.ReadSmall(filepath.Dir(path), file, maxDraft)
}

// Template edits pin the original bytes. Description edits pin the job ID.
// A draft with neither target creates a new job.
type jobDraft struct {
	data, original []byte
	target         string
	descriptionID  string
	spec           domain.Spec
	invalid        error
	preview        string
	wantEdit       bool
}

func descriptionDraft(j *control.Job) (*jobDraft, error) {
	if j.Result != "" || j.Latest() != nil && (j.Latest().Finalize != nil || j.Latest().OnFailure != nil) {
		return nil, errors.New("job is closing or already closed")
	}
	b := &jobDraft{descriptionID: j.ID, wantEdit: true}
	b.spec.Name = j.Spec.Name
	b.setDescription(j.Spec.Description)
	return b, nil
}

func (b *jobDraft) setDescription(text string) {
	b.spec.Description = text
	b.invalid = domain.ValidateDescription(text)
	b.preview = text
	b.data = []byte(text)
	if text != "" {
		// Keep the editor's final line ending separate from the stored text.
		b.data = append(b.data, '\n')
	}
}

func (b *jobDraft) action(request string) *control.Action {
	if b.descriptionID != "" {
		return &control.Action{Kind: "describe", Job: b.descriptionID, Description: b.spec.Description, RequestID: request}
	}
	return &control.Action{Kind: "submit", Spec: &b.spec, RequestID: request}
}

func (b *jobDraft) title() string {
	if b.descriptionID == "" {
		return "Job preview"
	}
	if b.spec.Description == "" {
		return "Clear description"
	}
	return "Description"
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
	name := "job.toml"
	if b.descriptionID != "" {
		name = "description.txt"
	}
	data, err := editBuffer(ctx, name, b.data)
	if err != nil {
		return err
	}
	if b.descriptionID != "" {
		text := strings.ReplaceAll(string(data), "\r\n", "\n")
		b.setDescription(strings.TrimSuffix(text, "\n"))
		return nil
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
	if g, ok := req["gpu"].(map[string]any); ok {
		g["vram"] = s.Requires.GPU.VRAM.String()
	}
	return toml.Marshal(doc)
}

func editorCommand(args []string) bool {
	return len(args) > 0 && args[0] == "new" ||
		len(args) == 2 && args[0] == "describe" ||
		len(args) > 1 && args[0] == "template" && (args[1] == "new" || args[1] == "edit")
}

type jobLookup func(string) (*control.Job, error)

// Read-only status responses contain display placeholders for commands.
// Do not turn them into runnable scripts, even in a local template.
func editableJob(st api.Status, ref string) (*control.Job, error) {
	if st.Access == cluster.Viewer || st.Access == cluster.None {
		return nil, errors.New("operator access required to edit or copy a job")
	}
	return control.ResolveJob(st.Jobs, ref)
}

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
	case args[0] == "describe":
		if len(args) != 2 {
			return nil, errors.New("usage: gdac describe JOB [TEXT]")
		}
		j, err := lookup(args[1])
		if err != nil {
			return nil, err
		}
		return descriptionDraft(j)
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
		if err := c.Call(ctx, o.via, "/v1/status", nil, &st); err != nil {
			return nil, err
		}
		return editableJob(st, ref)
	}
	if !editorCommand(args) {
		return templateCommand(o.dir, args, out, lookup)
	}
	if o.fromTUI {
		return errors.New("use :new, :describe JOB or :template new|edit NAME without global flags")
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
		case b.descriptionID != "":
			v.heading(b.title() + " · " + b.spec.Name)
			v.fields([2]string{"Job ID", b.descriptionID})
			for line := range strings.SplitSeq(b.preview, "\n") {
				v.line(2, "", line)
			}
			if failure != nil {
				v.line(0, "31", failure.Error())
			}
			fmt.Fprint(out, "[s] Save  [e] Edit  [q] Discard > ")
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
			if b.invalid == nil && b.descriptionID == "" {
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
					err = o.action(ctx, c, *b.action(o.request), out)
				}
				if err == nil {
					return nil
				}
				failure = err
			}
		}
	}
}
