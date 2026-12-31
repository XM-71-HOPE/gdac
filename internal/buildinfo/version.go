// Package buildinfo reports the identity of the running binary, without
// consulting a checkout, deployment, or remote daemon.
package buildinfo

import (
	"encoding/json"
	"fmt"
	"io"
	"runtime/debug"
)

type info struct {
	Version  string `json:"version"`
	Revision string `json:"revision"`
	Modified bool   `json:"modified"`
}

func read(b *debug.BuildInfo) info {
	v := info{Version: "devel"}
	if b == nil {
		return v
	}
	if b.Main.Version != "" && b.Main.Version != "(devel)" {
		v.Version = b.Main.Version
	}
	for _, s := range b.Settings {
		switch s.Key {
		case "vcs.revision":
			v.Revision = s.Value
		case "vcs.modified":
			v.Modified = s.Value == "true"
		}
	}
	return v
}

// Write reports the embedded module version and full VCS revision.
func Write(out io.Writer, program string, asJSON bool) error {
	b, _ := debug.ReadBuildInfo()
	return read(b).write(out, program, asJSON)
}

func (v info) write(out io.Writer, program string, asJSON bool) error {
	if asJSON {
		if v.Revision == "" {
			// Preserve the original gdac --json --version fallback.
			v.Revision = "devel"
		}
		enc := json.NewEncoder(out)
		enc.SetIndent("", "  ")
		return enc.Encode(v)
	}
	if v.Revision == "" {
		v.Revision = "unknown"
	}
	if v.Modified {
		v.Revision += "+modified"
	}
	_, err := fmt.Fprintln(out, program, v.Version, v.Revision)
	return err
}
