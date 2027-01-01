package main

import (
	"errors"
	"flag"
	"fmt"
	"io"
	"slices"
	"strings"

	"gdac/internal/diagnostic"
	"gdac/internal/identity"
)

// The public command catalog in help.go is also the parser's allowlist.
// Resolve the complete path before opening credentials, starting an editor
// or asking for confirmation. Never feed a migration hint back to dispatch.
func (o *commonOptions) parseCommand(args []string) ([]string, error) {
	if len(args) == 0 {
		return []string{"help"}, nil
	}
	if helpFlag(args[0]) {
		args = append([]string{"help"}, args[1:]...)
	}
	f := flag.NewFlagSet("gdac", flag.ContinueOnError)
	f.SetOutput(io.Discard)
	var legacy string
	f.StringVar(&o.dir, "dir", o.dir, "client credentials directory")
	var via string
	f.Func("via", "API endpoint", oneOption(&via))
	f.Func("node", "retired endpoint flag", oneOption(&legacy))
	f.BoolVar(&o.showVersion, "version", false, "show client version and revision")
	f.BoolVar(&o.json, "json", false, "print JSON")
	f.Func("request-id", "idempotency key", oneOption(&o.request))
	err := f.Parse(args)
	rest := f.Args()
	f.Visit(func(v *flag.Flag) {
		if v.Name == "dir" {
			o.explicitDir = true
		}
	})
	if legacy != "" {
		return nil, migration(rest, legacy)
	}
	if errors.Is(err, flag.ErrHelp) {
		return []string{"help"}, nil
	}
	if err != nil {
		return nil, err
	}
	if via != "" {
		o.via = via
		o.explicitVia = true
	}
	if o.via != "" && !identity.ValidName(o.via) {
		return nil, errors.New("invalid --via node")
	}
	if o.showVersion {
		if len(rest) > 0 || o.request != "" {
			return nil, errors.New("usage: gdac [--json] --version")
		}
		return nil, nil
	}
	if len(rest) == 0 {
		return nil, errors.New("missing command")
	}
	root := rest[0]
	if root == "help" {
		if len(rest) == 2 && helpFlag(rest[1]) {
			return []string{"help", "help"}, nil
		}
		if len(rest) > 1 && !(len(rest) == 2 && subcommands[rest[1]] != nil) && retired(rest[1:]) {
			return nil, migration(rest[1:], "")
		}
		return rest, nil
	}
	if retired(rest) {
		return nil, migration(rest, "")
	}
	if _, ok := lookupTopic(root); !ok || strings.Contains(root, " ") {
		return nil, diagnostic.Errorf("unknown_command", "unknown command %q. See gdac help", root)
	}
	if len(rest) == 2 && helpFlag(rest[1]) {
		return []string{"help", root}, nil
	}
	if root == "plan" {
		// plan also accepts --json in its own flag set.
		for _, arg := range rest[1:] {
			if !strings.HasPrefix(arg, "-") || arg == "--" || arg == "-" {
				break
			}
			if arg == "--json" || arg == "-json" || arg == "--json=true" {
				o.json = true
			}
		}
	}
	if subcommands[root] == nil || root == "job" && len(rest) == 2 {
		return rest, nil
	}
	if len(rest) == 1 {
		return []string{"help", root}, nil
	}
	action := rest[1]
	if _, ok := lookupTopic(root + " " + action); !ok {
		return nil, diagnostic.Errorf("unknown_command", "unknown %s command %q. See gdac help %s", root, action, root)
	}
	tail := rest[2:]
	if len(tail) == 1 && helpFlag(tail[0]) {
		return []string{"help", root, action}, nil
	}
	// Route the validated public path to the existing operation handlers.
	switch root {
	case "runtime":
		if len(tail) == 2 && helpFlag(tail[1]) {
			return []string{"help", "runtime", action}, nil
		}
		for _, arg := range tail {
			if arg == "--json" || arg == "--json=true" {
				o.json = true
			}
		}
		action = "runtime-" + action
	case "node":
		switch action {
		case "allow-unsandboxed":
			return append([]string{action}, tail...), nil
		case "storage":
			if len(tail) == 2 && tail[1] == "--json" {
				o.json = true
				tail = tail[:1]
			}
			if len(tail) != 1 || !identity.ValidName(tail[0]) {
				return nil, errors.New("usage: gdac node storage NODE")
			}
			return []string{"node-storage", tail[0]}, nil
		case "roots":
			if len(tail) == 0 {
				return []string{"help", "node", "roots"}, nil
			}
			if len(tail) == 2 && helpFlag(tail[1]) {
				return []string{"help", "node", "roots", tail[0]}, nil
			}
			if tail[0] == "list" && slices.Contains(tail[1:], "--json") {
				o.json = true
				tail = slices.DeleteFunc(slices.Clone(tail), func(arg string) bool { return arg == "--json" })
			}
			return append([]string{"roots"}, tail...), nil
		case "inspect":
			if len(tail) != 1 {
				return nil, errors.New("usage: gdac node inspect NODE")
			}
			return []string{"node", tail[0]}, nil
		case "gc":
			return append([]string{"gc"}, tail...), nil
		default:
			// A node ID can itself be a setting name. Reject a command
			// that could silently edit a different node under the old order.
			if len(tail) == 3 && tail[0] == "--" {
				tail = tail[1:]
			} else if len(tail) == 2 && nodeSetting(tail[0]) && action != tail[0] {
				return nil, diagnostic.Errorf("retired_syntax", "Ambiguous node and setting. Use gdac node %s -- %s VALUE to select node %s. See gdac help node.", action, tail[0], tail[0])
			}
			if len(tail) != 2 {
				return nil, fmt.Errorf("usage: gdac node %s NODE VALUE", action)
			}
			return []string{"node", tail[0], action, tail[1]}, nil
		}
	case "network":
		switch action {
		case "list":
			action = "network"
		case "create":
			action = "init"
		case "forget":
			action = "forget-node"
		}
	case "job":
		if action == "export" {
			action = "job-export"
		}
	case "package":
		if action == "export" {
			action = "package-export"
		}
		if action == "list" {
			action = "storage"
		}
	case "template":
		if action != "list" {
			return rest, nil
		}
		action = "templates"
	}
	return append([]string{action}, tail...), nil
}

func nodeSetting(word string) bool {
	switch word {
	case "labels", "sharing", "auto-transfer", "backfill", "max-cpu-only-jobs", "max-parallel-preparations", "preparation-lookahead", "auto-gc", "instance-retention", "storage-limit":
		return true
	}
	return false
}

var moved = map[string]string{
	"templates":  "template list",
	"invite":     "network invite",
	"access":     "network access",
	"recover":    "network recover",
	"revoke":     "network revoke",
	"remove":     "network remove",
	"join":       "network join",
	"leave":      "network leave",
	"storage":    "package list",
	"prune":      "package prune",
	"verify":     "package verify",
	"transfer":   "package transfer",
	"link":       "package link",
	"import":     "package import",
	"unlink":     "package unlink",
	"allow-auto": "package allow-auto",
	"pin":        "package pin",
	"gc":         "node gc",
}

func retired(args []string) bool {
	if len(args) == 0 {
		return false
	}
	if moved[args[0]] != "" {
		return true
	}
	if len(args) == 2 && helpFlag(args[1]) {
		return false
	}
	switch args[0] {
	case "network":
		return len(args) == 1 || strings.HasPrefix(args[1], "-")
	case "template":
		return len(args) == 1 || args[1] == "remove"
	case "node":
		if len(args) < 2 {
			return false
		}
		_, ok := lookupTopic("node " + args[1])
		return !ok && (len(args) == 2 || len(args) == 4)
	}
	return false
}

// Do not echo arbitrary operands (paths, secrets, command text). For a
// simple catalog lookup both node identities can safely be shown together.
func migration(args []string, endpoint string) error {
	hint := ""
	if len(args) > 0 {
		hint = moved[args[0]]
		switch args[0] {
		case "network":
			if len(args) == 1 || strings.HasPrefix(args[1], "-") {
				hint = "network list"
				if len(args) == 2 && (args[1] == "-s" || args[1] == "--short" || args[1] == "--shortstat") {
					hint += " " + args[1]
				}
			}
		case "template":
			if len(args) == 1 {
				hint = "template list"
			} else if args[1] == "remove" {
				hint = "template rm"
			}
		case "pin":
			if len(args) == 3 && args[2] == "false" {
				hint = "package unpin"
			}
		case "node":
			hint = "node inspect"
			if len(args) == 2 && identity.ValidName(args[1]) {
				hint += " " + args[1]
			}
			if len(args) == 4 {
				if nodeSetting(args[2]) {
					hint = "node " + args[2]
					if identity.ValidName(args[1]) {
						hint += " " + args[1]
						if args[2] != "labels" && (args[3] == "on" || args[3] == "off") {
							hint += " " + args[3]
						}
					}
				} else {
					hint = "help node"
				}
			}
		case "gc":
			if identity.ValidName(endpoint) {
				hint += " " + endpoint
			}
		case "storage", "jobs":
			if hint == "" {
				hint = "jobs"
			}
			if len(args) == 3 && args[1] == "--node" && identity.ValidName(args[2]) {
				hint += " --node " + args[2]
			}
		}
	}
	if endpoint != "" {
		if len(args) > 0 && identity.ValidName(endpoint) {
			switch args[0] {
			case "verify", "link", "import", "unlink", "pin", "prune":
				if slices.Contains(args, "--node") {
					hint = "help package"
				} else {
					hint += " --node " + endpoint
				}
			}
		}
		if hint == "" && len(args) > 0 {
			if _, ok := lookupTopic(args[0]); ok && !strings.Contains(args[0], " ") {
				hint = args[0]
				if subcommands[hint] != nil {
					hint = "help " + hint
				}
			}
		}
		if hint == "" || !identity.ValidName(endpoint) {
			return diagnostic.Errorf("retired_syntax", "Global --node was replaced by --via. Keep command-specific --node filters.")
		}
		hint = "--via " + endpoint + " " + hint
	}
	return diagnostic.Errorf("retired_syntax", "This command has been replaced. Use gdac %s instead.", hint)
}

func commandNames(parent string) []string {
	var names []string
	if parent == "" {
		for _, g := range helpGroups {
			for _, t := range g.topics {
				names = append(names, t.verb())
			}
		}
	} else {
		for _, t := range subcommands[parent] {
			names = append(names, t.verb())
		}
	}
	slices.Sort(names)
	return names
}

func publicName(op string) string {
	switch op {
	case "runtime-setup":
		return "runtime setup"
	case "runtime-check":
		return "runtime check"
	case "allow-unsandboxed":
		return "node allow-unsandboxed"
	case "node-storage":
		return "node storage"
	case "network":
		return "network list"
	case "forget-node":
		return "network forget"
	case "inspect", "rm", "unpin", "forget":
		return "package " + op
	}
	if name := moved[op]; name != "" {
		return name
	}
	return op
}
