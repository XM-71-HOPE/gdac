package main

import (
	"errors"
	"fmt"
	"io"
	"runtime/debug"
	"strings"

	"gdac/internal/diagnostic"
	"gdac/internal/identity"
)

func (o commonOptions) validateOptions(args []string) error {
	if o.explicitVia {
		switch args[0] {
		case "init", "join", "leave", "revoke", "start", "stop", "recover":
			return diagnostic.Errorf("unsupported_operation", "%s does not support --via", publicName(args[0]))
		}
	}
	if o.request != "" {
		switch args[0] {
		case "publish", "retry-publish", "abandon-publish", "submit", "new", "describe", "rename", "priority", "preemptible", "can-preempt", "pause", "resume", "cancel", "retry-cancel", "kill", "retry":
		case "node":
			if len(args) != 4 {
				return errors.New("--request-id requires a node policy change")
			}
		default:
			return diagnostic.Errorf("unsupported_operation", "%s does not support --request-id", publicName(args[0]))
		}
		if !identity.ValidName(o.request) {
			return errors.New("invalid request ID")
		}
	}
	if !o.json {
		return nil
	}
	switch args[0] {
	case "describe":
		if len(args) != 2 {
			return nil
		}
	case "template", "init", "start", "stop", "join", "leave", "invite", "recover", "revoke", "tui", "new", "logs", "help":
	default:
		return nil
	}
	return diagnostic.Errorf("unsupported_format", "%s does not support --json", publicName(args[0]))
}

func version(out io.Writer, asJSON bool) error {
	revision := "devel"
	dirty := false
	if info, ok := debug.ReadBuildInfo(); ok {
		for _, s := range info.Settings {
			switch s.Key {
			case "vcs.revision":
				revision = s.Value
			case "vcs.modified":
				dirty = s.Value == "true"
			}
		}
	}
	if asJSON {
		return printJSON(out, map[string]any{"revision": revision, "modified": dirty})
	}
	if dirty {
		revision += "+modified"
	}
	_, err := fmt.Fprintln(out, "gdac", revision)
	return err
}

func oneOption(dst *string) func(string) error {
	seen := false
	return func(value string) error {
		if seen || value == "" || strings.HasPrefix(value, "-") {
			return errors.New("expected a single nonempty value")
		}
		*dst, seen = value, true
		return nil
	}
}
