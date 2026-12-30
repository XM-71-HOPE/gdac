package daemon

import (
	"testing"

	"gdac/internal/packages"
)

func TestManifestReportT83(t *testing.T) {
	report := manifestReport{Manifest: packages.Manifest{{Path: "tokens", Dir: true}}}
	report.Result.Digest, report.Result.Size, _ = report.Manifest.Identify()
	if r := report.checked(); r.Error != "" {
		t.Fatal(r.Error)
	}
	report.Result.Size++
	if r := report.checked(); r.Error == "" {
		t.Fatal("accepted false size")
	}
	report.Result.Size--
	report.Manifest[0].Path = "../other"
	if r := report.checked(); r.Error == "" {
		t.Fatal("accepted invalid path")
	}
	report.Manifest = nil
	if r := report.checked(); r.Error == "" {
		t.Fatal("accepted absent manifest")
	}
}
