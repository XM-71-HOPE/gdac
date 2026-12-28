package main

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	"gdac/internal/config"
	"gdac/internal/domain"
	"gdac/internal/identity"
	"gdac/internal/packages"
	"golang.org/x/sys/unix"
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
	return packages.ReadSmall(root, name+".toml", maxDraft)
}

func templateNames(home string) ([]string, error) {
	dir := filepath.Join(home, "templates")
	files, err := os.ReadDir(dir)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return nil, err
	}
	names := []string{}
	for _, entry := range files {
		if name, ok := strings.CutSuffix(entry.Name(), ".toml"); ok && entry.Type().IsRegular() && identity.ValidName(name) {
			names = append(names, "@"+name)
		}
	}
	return names, nil
}

func listTemplates(home string, json bool, out io.Writer) error {
	names, err := templateNames(home)
	if err != nil {
		return err
	}
	if json {
		return printJSON(out, names)
	}
	if v := terminalReport(out); v != nil {
		v.templates(home, names, fullReport)
		return nil
	}
	if len(names) == 0 {
		fmt.Fprintln(out, "No templates yet. Create one with gdac template new NAME.")
	}
	for _, name := range names {
		fmt.Fprintln(out, name)
	}
	return nil
}

func templateName(value string) (string, error) {
	name := strings.TrimPrefix(value, "@")
	if !identity.ValidName(name) {
		return "", errors.New("use 1–96 letters, digits, dots, underscores or hyphens, starting with a letter or digit")
	}
	return "@" + name, nil
}

func unusedTemplate(home, name string) error {
	if info, err := os.Stat(home); err != nil || !info.IsDir() {
		return errors.New("missing client directory. Set GDAC_HOME or pass --dir CLIENT_DIR")
	}
	_, err := os.Lstat(filepath.Join(home, "templates", name[1:]+".toml"))
	if err == nil {
		return fmt.Errorf("%s already exists", name)
	}
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	return err
}

// A nil original creates a new file, never overwriting. A nil replacement
// removes the version that was read before confirmation. Serialize writers
// only for the final comparison and atomic change, never during editing.
func changeTemplate(home, value string, data, original []byte) error {
	name, err := templateName(value)
	if err != nil {
		return err
	}
	if home == "" || data == nil && original == nil {
		return errors.New("missing client directory or template")
	}
	if len(data) > maxDraft {
		return errors.New("template exceeds 256 KiB")
	}
	if data != nil {
		if _, err := domain.ParseSpec(data); err != nil {
			return err
		}
	}
	dir := filepath.Join(home, "templates")
	if err := os.Mkdir(dir, 0700); err != nil && !errors.Is(err, os.ErrExist) {
		return err
	}
	fd, err := unix.Openat2(unix.AT_FDCWD, dir, &unix.OpenHow{
		Flags: unix.O_DIRECTORY | unix.O_CLOEXEC | unix.O_RDONLY, Resolve: unix.RESOLVE_NO_SYMLINKS,
	})
	if err != nil {
		return err
	}
	defer unix.Close(fd)
	if err := unix.Flock(fd, unix.LOCK_EX); err != nil {
		return err
	}
	file := name[1:] + ".toml"
	flags := uint(unix.RENAME_NOREPLACE)
	if original != nil {
		current, err := jobFile(home, name)
		if err != nil {
			return err
		}
		if !bytes.Equal(current, original) {
			return fmt.Errorf("%s changed on disk. Reopen it or save under a different name", name)
		}
		flags = 0
	}
	if data == nil {
		if err := unix.Unlinkat(fd, file, 0); err != nil {
			return err
		}
		return unix.Fsync(fd)
	}
	tmp := ".pending-" + config.ID()
	h, err := unix.Openat(fd, tmp, unix.O_WRONLY|unix.O_CLOEXEC|unix.O_CREAT|unix.O_EXCL, 0600)
	if err != nil {
		return err
	}
	defer unix.Unlinkat(fd, tmp, 0)
	f := os.NewFile(uintptr(h), tmp)
	_, writeErr := f.Write(data)
	if err := errors.Join(writeErr, f.Sync(), f.Close()); err != nil {
		return err
	}
	if err := unix.Renameat2(fd, tmp, fd, file, flags); err != nil {
		if errors.Is(err, os.ErrExist) {
			return fmt.Errorf("%s already exists", name)
		}
		return err
	}
	return unix.Fsync(fd)
}

func writeTemplate(home, value string, data, original []byte, out io.Writer) error {
	if err := changeTemplate(home, value, data, original); err != nil {
		return err
	}
	name, _ := templateName(value)
	if v := terminalReport(out); v != nil {
		v.receipt("Saved " + name)
		return nil
	}
	fmt.Fprintln(out, "Saved", name)
	return nil
}

func templateCommand(home string, args []string, json bool, out io.Writer, lookup jobLookup) error {
	if len(args) == 1 || len(args) == 2 && args[1] == "list" {
		return listTemplates(home, json, out)
	}
	if len(args) == 4 && args[1] == "save" {
		j, err := lookup(args[2])
		if err != nil {
			return err
		}
		data, err := jobTOML(j)
		if err != nil {
			return err
		}
		return writeTemplate(home, args[3], data, nil, out)
	}
	if len(args) == 3 && (args[1] == "show" || args[1] == "remove") || len(args) == 4 && args[1] == "copy" {
		name, err := templateName(args[2])
		if err != nil {
			return err
		}
		data, err := jobFile(home, name)
		if err != nil {
			return err
		}
		switch args[1] {
		case "show":
			_, err = out.Write(data)
			return err
		case "copy":
			return writeTemplate(home, args[3], data, nil, out)
		case "remove":
			if err := changeTemplate(home, name, nil, data); err != nil {
				return err
			}
			if v := terminalReport(out); v != nil {
				v.receipt("Removed " + name)
				return nil
			}
			fmt.Fprintln(out, "Removed", name)
			return nil
		}
	}
	return errors.New("usage: gdac template [list | new|edit|show|remove NAME | copy SOURCE NAME | save JOB NAME]")
}
