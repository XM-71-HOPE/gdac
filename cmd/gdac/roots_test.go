package main

import (
	"bytes"
	"context"
	"strings"
	"testing"
)

func TestRootsCommandsT84(t *testing.T) {
	for _, line := range []string{"node roots list --json", "--json node roots list --node desk"} {
		var opts commonOptions
		args, err := opts.parseCommand(strings.Fields(line))
		if err != nil || !opts.json || args[0] != "roots" || args[1] != "list" {
			t.Fatal(line, args, err)
		}
	}
	t.Setenv("GDAC_NODE_DIR", t.TempDir())
	for _, line := range []string{"--via desk node roots add /data", "--dir /client node roots remove /data", "node roots add /data --node worker", "node roots add /data --force", "node roots remove /data/../other"} {
		if err := run(strings.Fields(line), nil, new(bytes.Buffer)); err == nil {
			t.Fatal(line)
		}
	}
	o := commonOptions{fromTUI: true}
	if err := o.run(context.Background(), strings.Fields("node roots add /data"), nil, new(bytes.Buffer)); err == nil || !strings.Contains(err.Error(), "TUI") {
		t.Fatal(err)
	}
}
