package main

import (
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	"gdac/internal/identity"
	"gdac/internal/packages"
)

// Templates are local TOML files. A submission always snapshots the full
// definition, so later edits cannot change a waiting or suspended job.
func jobFile(home, value string) ([]byte, error) {
	name, ok := strings.CutPrefix(value, "@")
	if !ok {
		return os.ReadFile(value)
	}
	if home == "" || !identity.ValidName(name) {
		return nil, errors.New("expected @NAME and a client directory")
	}
	root, err := filepath.Abs(filepath.Join(home, "templates"))
	if err != nil {
		return nil, err
	}
	return packages.ReadSmall(root, name+".toml", 256<<10)
}

func listTemplates(home string, json bool, out io.Writer) error {
	dir := filepath.Join(home, "templates")
	files, err := os.ReadDir(dir)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	names := []string{}
	for _, entry := range files {
		if name, ok := strings.CutSuffix(entry.Name(), ".toml"); ok && entry.Type().IsRegular() && identity.ValidName(name) {
			names = append(names, "@"+name)
		}
	}
	if json {
		return printJSON(out, names)
	}
	if len(names) == 0 {
		fmt.Fprintf(out, "No templates yet. Place a NAME.toml file in %s.\n", clean(dir))
	}
	for _, name := range names {
		fmt.Fprintln(out, name)
	}
	return nil
}
