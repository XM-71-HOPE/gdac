package main

import (
	"bytes"
	"os"
	"strings"
	"testing"

	"gdac/internal/api"
	"gdac/internal/control"
	"gdac/internal/packages"
)

func TestStorageLimitHelpAndReportT88(t *testing.T) {
	t.Setenv("GDAC_HOME", t.TempDir())
	for line, want := range map[string]string{"help node storage": "Available", "node storage --help": "filesystem", "help node storage-limit": "200GiB", "node storage-limit --help": "unlimited", "help check": "1.*.0-alpha.*", "package import --help": "1.3.0-alpha.2"} {
		var out, stderr bytes.Buffer
		if execute(strings.Fields(line), nil, &out, &stderr) != 0 || !strings.Contains(out.String(), want) {
			t.Fatal(line, out.String(), stderr.String())
		}
	}
	var out bytes.Buffer
	r := &report{Writer: &out, width: 100}
	r.storageUsage(api.StorageUsage{Node: "rent", Usage: packages.Usage{Used: 210 << 30, Free: 80 << 30}, Limit: new(int64(200 << 30)), Over: 10 << 30})
	for _, want := range []string{"rent", "200 GiB", "210 GiB", "80 GiB", "0 B", "Over limit by 10 GiB", "Environments"} {
		if !strings.Contains(out.String(), want) {
			t.Fatal(out.String())
		}
	}
}

func TestPrereleaseTemplateAndInspectorT87(t *testing.T) {
	dir := t.TempDir()
	if err := os.Mkdir(dir+"/templates", 0700); err != nil {
		t.Fatal(err)
	}
	data := `name="train"
[requires]
ram="1 GiB"
[requires.package]
data={name="pkg",version="1.*.0-alpha.*"}
[environment]
package="env@2.0.0-rc.*"
[commands]
start="true"
[publish]
"result@1.0.0-x"="out"`
	if err := os.WriteFile(dir+"/templates/test.toml", []byte(data), 0600); err != nil {
		t.Fatal(err)
	}
	info, err := readTemplateSummary(dir, "@test")
	if err != nil || info.environment != "env@2.0.0-rc.*" {
		t.Fatal(info, err)
	}
	d := dashboardFixture()
	for _, j := range d.view.Jobs {
		j.Spec.Environment.Package = info.environment
		j.Inputs = map[string]control.Input{"gdac-environment": {Name: "env", Version: "2.0.0-rc.7"}}
		sheet := detailSheet{d: &d, width: 88}
		sheet.job(j)
		if text := strings.Join(sheet.lines, "\n"); !strings.Contains(text, "2.0.0-rc.7") || !strings.Contains(text, info.environment) {
			t.Fatal(text)
		}
		return
	}
	t.Fatal("missing job fixture")
}
