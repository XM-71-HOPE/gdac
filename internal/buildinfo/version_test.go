package buildinfo

import (
	"bytes"
	"encoding/json"
	"runtime/debug"
	"testing"
)

func TestBuildVersions(t *testing.T) {
	const pseudo = "v0.0.0-20260601000000-abcdef123456+dirty"
	for _, tc := range []struct {
		name  string
		build *debug.BuildInfo
		text  string
		json  info
	}{
		{
			"tag", &debug.BuildInfo{
				Main:     debug.Module{Version: "v1.2.3-alpha.7"},
				Settings: []debug.BuildSetting{{Key: "vcs.revision", Value: "abbcdd"}, {Key: "vcs.modified", Value: "false"}},
			},
			"v1.2.3-alpha.7 abbcdd", info{"v1.2.3-alpha.7", "abbcdd", false},
		},
		{
			"dirty", &debug.BuildInfo{
				Main:     debug.Module{Version: pseudo},
				Settings: []debug.BuildSetting{{Key: "vcs.modified", Value: "true"}, {Key: "vcs.revision", Value: "abcdef123456"}},
			},
			pseudo + " abcdef123456+modified", info{pseudo, "abcdef123456", true},
		},
		{"no-vcs", &debug.BuildInfo{Main: debug.Module{Version: "(devel)"}}, "devel unknown", info{"devel", "devel", false}},
		{"version-only", &debug.BuildInfo{Main: debug.Module{Version: "v1.2.3"}}, "v1.2.3 unknown", info{"v1.2.3", "devel", false}},
		{"no-build-info", nil, "devel unknown", info{"devel", "devel", false}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got := read(tc.build)
			for _, name := range []string{"gdac", "gdacd"} {
				var out bytes.Buffer
				if err := got.write(&out, name, false); err != nil || out.String() != name+" "+tc.text+"\n" {
					t.Fatal(out.String(), err)
				}
				out.Reset()
				if err := got.write(&out, name, true); err != nil {
					t.Fatal(err)
				}
				var j map[string]any
				if err := json.Unmarshal(out.Bytes(), &j); err != nil || j["version"] != tc.json.Version || j["revision"] != tc.json.Revision || j["modified"] != tc.json.Modified {
					t.Fatal(j, err)
				}
			}
		})
	}
}
