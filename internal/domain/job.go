package domain

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"regexp"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"

	"gdac/internal/identity"
	"github.com/pelletier/go-toml/v2"
)

type Commands struct {
	Start     string `json:"start"`
	Interrupt string `json:"interrupt,omitempty"`
	Resume    string `json:"resume,omitempty"`
	Finalize  string `json:"finalize,omitempty"`
	OnFailure string `json:"on_failure,omitempty"`
}

type PackageRequirement struct {
	Name    string `json:"name"`
	Version string `json:"version"`
}

type JobRequirements struct {
	Requirements
	Packages map[string]PackageRequirement `json:"package,omitempty"`
}

var pythonMinor = regexp.MustCompile(`^3[.](0|[1-9][0-9]?)$`)

type Environment struct {
	Writable *bool             `json:"writable,omitempty"`
	Package  string            `json:"package,omitempty"`
	Runtime  string            `json:"runtime,omitempty"`
	Config   EnvironmentConfig `json:"config,omitempty"`
}

type EnvironmentConfig struct {
	Python       string   `json:"python,omitempty"`
	Manager      string   `json:"manager,omitempty"`
	Dependencies []string `json:"dependencies,omitempty"`
	Project      string   `json:"project,omitempty"`
	Image        string   `json:"image,omitempty"`
}

type Spec struct {
	Publish      map[string]string `json:"publish,omitempty"`
	Name         string            `json:"name"`
	Description  string            `json:"description,omitempty"`
	Commands     Commands          `json:"commands"`
	Requires     JobRequirements   `json:"requires"`
	Prefers      Preference        `json:"prefers,omitempty"`
	Environment  Environment       `json:"environment,omitempty"`
	Priority     Priority          `json:"priority"`
	CanPreempt   *bool             `json:"can_preempt,omitempty"`
	Preemptible  *bool             `json:"preemptible,omitempty"`
	Require      []string          `json:"require,omitempty"`
	When         []string          `json:"when,omitempty"`
	AutoTransfer bool              `json:"auto_transfer,omitempty"`
}

func ParseSpec(data []byte) (Spec, error) { return ParseNamedSpec(data, nil) }

func ValidJobName(name string) bool {
	return name != "" && name == strings.TrimSpace(name) && !strings.Contains(name, ":") && !strings.HasPrefix(name, "@") && !strings.HasPrefix(name, "#") && strings.IndexFunc(name, unicode.IsControl) < 0
}

const MaxDescriptionBytes = 4096

// ValidateDescription preserves free-form text while excluding terminal and
// bidirectional controls that can change how adjacent fields are displayed.
func ValidateDescription(text string) error {
	if len(text) > MaxDescriptionBytes {
		return fmt.Errorf("job description exceeds %d bytes", MaxDescriptionBytes)
	}
	if !utf8.ValidString(text) {
		return errors.New("job description must be valid UTF-8")
	}
	for _, r := range text {
		if r != '\n' && r != '\t' && (unicode.IsControl(r) || unicode.Is(unicode.Bidi_Control, r)) {
			return errors.New("job description contains a control character other than a newline or tab")
		}
	}
	return nil
}

func ParseNamedSpec(data []byte, name *string) (Spec, error) {
	var raw map[string]any
	if err := toml.Unmarshal(data, &raw); err != nil {
		return Spec{}, err
	}
	if name != nil {
		raw["name"] = *name
	}
	return SpecFromDocument(raw)
}

// SpecFromDocument takes ownership of a decoded job document. Apply
// overrides first so every source uses the same strict schema and checks.
func SpecFromDocument(raw map[string]any) (Spec, error) {
	if _, ok := raw["preemption"]; ok {
		return Spec{}, errors.New("unknown job table [preemption]. Put can_preempt and preemptible at the top level before the first TOML table")
	}
	if ref, ok := raw["environment"].(string); ok {
		raw["environment"] = map[string]string{"package": ref}
	}
	b, err := json.Marshal(raw)
	if err != nil {
		return Spec{}, err
	}
	d := json.NewDecoder(bytes.NewReader(b))
	d.DisallowUnknownFields()
	var spec Spec
	if err := d.Decode(&spec); err != nil {
		return Spec{}, err
	}
	return spec, spec.Validate()
}

func (s Spec) Validate() error {
	if !ValidJobName(s.Name) {
		return errors.New("set a job name without colons, control characters, surrounding whitespace or a leading @ or #")
	}
	if err := ValidateDescription(s.Description); err != nil {
		return err
	}
	if strings.TrimSpace(s.Commands.Start) == "" {
		return errors.New("commands.start is required")
	}
	c := s.Commands
	for _, cmd := range []string{c.Start, c.Resume, c.Finalize, c.Interrupt, c.OnFailure} {
		if strings.ContainsRune(cmd, 0) || (cmd != "" && strings.TrimSpace(cmd) == "") {
			return errors.New("invalid empty command or NUL byte")
		}
	}
	if (c.Interrupt == "") != (c.Resume == "") {
		return errors.New("interrupt and resume must be specified together")
	}
	for _, ref := range slices.Sorted(maps.Keys(s.Publish)) {
		if err := ValidateOutput(ref, s.Publish[ref]); err != nil {
			return err
		}
		name, v, _ := strings.Cut(ref, "@")
		if env := s.Environment.Requirement(); env.Name == name && env.requiresExactly(v) {
			return fmt.Errorf("cannot publish required environment %s", ref)
		}
		for _, input := range s.Requires.Packages {
			if input.Name == name && input.requiresExactly(v) {
				return fmt.Errorf("cannot publish required input %s", ref)
			}
		}
	}
	if err := s.Requires.Validate(); err != nil {
		return err
	}
	for _, alias := range slices.Sorted(maps.Keys(s.Requires.Packages)) {
		if !identity.ValidName(alias) || alias == "gdac-environment" {
			return fmt.Errorf("invalid input alias %q", alias)
		}
		if err := s.Requires.Packages[alias].Validate(); err != nil {
			return err
		}
	}
	if p := s.Prefers.GPU; s.Requires.GPU.IsZero() && (p.Model != "" || p.Vendor != "" || len(p.Labels) > 0) {
		return errors.New("GPU preferences require a GPU request")
	}
	if err := s.ValidateEnvironment(false); err != nil {
		return err
	}
	for _, rule := range s.Require {
		id, event := Dependency(rule)
		if strings.TrimSpace(id) == "" || (event != "start" && event != "success" && event != "closed") {
			return fmt.Errorf("invalid dependency %q", rule)
		}
	}
	for _, rule := range s.When {
		id, state, ok := strings.Cut(rule, ":")
		if !ok || strings.TrimSpace(id) == "" || state != "running" {
			return fmt.Errorf("expected JOB:running, got %q", rule)
		}
	}
	return nil
}

// Requirement uses the same selector grammar as an ordinary input.
func (e Environment) Requirement() PackageRequirement {
	name, version, _ := strings.Cut(e.Package, "@")
	return PackageRequirement{Name: name, Version: version}
}

// ValidateEnvironment allows the reserved project alias only after resolving an environment package.
func (s Spec) ValidateEnvironment(resolved bool) error {
	e := s.Environment
	if e.Config.Python != "" && (e.Runtime != "venv" || !ValidPythonMinor(e.Config.Python)) {
		return errors.New("environment.config.python requires a venv and a Python minor version such as 3.12")
	}
	if e.Package == "" && e.Runtime != "venv" && e.Writable != nil {
		return errors.New("writable is only supported for venv environments")
	}
	if e.Package != "" {
		if e.Requirement().Validate() != nil || e.Runtime != "" || e.Config.Manager != "" || len(e.Config.Dependencies) > 0 || e.Config.Project != "" || e.Config.Image != "" {
			return errors.New("specify an environment package as name@selector without inline runtime settings")
		}
	}
	switch e.Runtime {
	case "", "native":
		if e.Config.Manager != "" || len(e.Config.Dependencies) > 0 || e.Config.Project != "" || e.Config.Image != "" {
			return errors.New("native jobs do not accept runtime configuration")
		}
	case "venv":
		if e.Config.Manager != "" && e.Config.Manager != "uv" || e.Config.Image != "" {
			return errors.New("venv requires uv and no container image")
		}
		if p := e.Config.Project; p != "" {
			if _, ok := s.Requires.Packages[p]; (!ok && !(resolved && p == "gdac-environment")) || len(e.Config.Dependencies) > 0 {
				return errors.New("venv project must be one input alias, without inline dependencies")
			}
		}
		for _, dep := range e.Config.Dependencies {
			if strings.TrimSpace(dep) == "" || strings.HasPrefix(strings.TrimSpace(dep), "-") {
				return errors.New("invalid venv dependency")
			}
		}
	case "docker":
		if e.Config.Image == "" || strings.HasPrefix(e.Config.Image, "-") || e.Config.Project != "" || e.Config.Manager != "" || len(e.Config.Dependencies) > 0 {
			return errors.New("docker requires an image and no venv configuration")
		}
	default:
		return fmt.Errorf("unsupported runtime %q", e.Runtime)
	}
	return nil
}

func ValidateOutput(ref, path string) error {
	name, version, ok := strings.Cut(ref, "@")
	if !ok || !PackageName(name) || !ValidVersion(version) {
		return fmt.Errorf("expected a publication target name@major.minor.patch with optional -prerelease, got %q", ref)
	}
	if !OutputPath(path) {
		return fmt.Errorf("expected a subdirectory relative to outputs for %s", ref)
	}
	return nil
}
func OutputPath(path string) bool {
	return path != "." && fs.ValidPath(path) && len(path) <= 4096 && !strings.Contains(path, `\`) && strings.IndexFunc(path, unicode.IsControl) < 0
}

func Dependency(rule string) (string, string) {
	id, event, ok := strings.Cut(rule, ":")
	if !ok {
		event = "closed"
	}
	return id, event
}

func Enabled(p *bool) bool           { return p == nil || *p }
func ValidPythonMinor(v string) bool { return pythonMinor.MatchString(v) }
