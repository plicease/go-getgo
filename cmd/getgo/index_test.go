package main

import (
	"encoding/json"
	"os"
	"strings"
	"testing"
)

// fixture returns the releases in testdata/index.json: a prerelease, then
// 1.98.12, 1.99.10 (the newest stable one) and 1.99.9. Only 1.98.12 has an
// archive for linux/mips.
func fixture(t *testing.T) []release {
	t.Helper()
	data, err := os.ReadFile("testdata/index.json")
	if err != nil {
		t.Fatal(err)
	}
	var releases []release
	if err := json.Unmarshal(data, &releases); err != nil {
		t.Fatal(err)
	}
	return releases
}

func TestLatest(t *testing.T) {
	for _, platform := range []string{"linux-amd64", "linux-arm64", "darwin-arm64"} {
		goos, goarch, _ := strings.Cut(platform, "-")
		version, f, err := latest(fixture(t), goos, goarch)
		if err != nil {
			t.Errorf("%s: %v", platform, err)
			continue
		}
		if version != "1.99.10" {
			t.Errorf("%s: version %q, want 1.99.10", platform, version)
		}
		if want := "go1.99.10." + platform + ".tar.gz"; f.Filename != want {
			t.Errorf("%s: filename %q, want %q", platform, f.Filename, want)
		}
	}
}

func TestLatestErrors(t *testing.T) {
	stable := func(version, filename, sha string) []release {
		return []release{{Version: version, Stable: true, Files: []file{
			{Filename: filename, OS: "linux", Arch: "amd64", SHA256: sha, Kind: "archive"},
		}}}
	}
	sum := strings.Repeat("0", 64)

	for _, tt := range []struct {
		name         string
		releases     []release
		goos, goarch string
		want         string
	}{
		{"unknown platform", fixture(t), "plan9", "mips", "no binary archive for plan9/mips"},
		{"platform only in an older release", fixture(t), "linux", "mips", "go1.99.10 has no binary archive"},
		{"zip archive", fixture(t), "windows", "amd64", "unsupported archive"},
		{"empty index", nil, "linux", "amd64", "no stable release"},
		{"only a prerelease", fixture(t)[:1], "linux", "amd64", "no stable release"},
		{"bad version", stable("go1/../..", "x", sum), "linux", "amd64", "malformed index"},
		{"bad filename", stable("go1.99.0", "../x.tar.gz", sum), "linux", "amd64", "unsupported archive"},
		{"no checksum", stable("go1.99.0", "go1.99.0.linux-amd64.tar.gz", ""), "linux", "amd64", "malformed index"},
	} {
		_, _, err := latest(tt.releases, tt.goos, tt.goarch)
		if err == nil || !strings.Contains(err.Error(), tt.want) {
			t.Errorf("%s: error %v, want one containing %q", tt.name, err, tt.want)
		}
	}
}

func TestNewer(t *testing.T) {
	ordered := []string{"go1.9", "go1.20", "go1.21.0", "go1.21.9", "go1.21.10", "go2.0"}
	for i, a := range ordered {
		for j, b := range ordered {
			if got, want := newer(a, b), i > j; got != want {
				t.Errorf("newer(%s, %s) = %v, want %v", a, b, got, want)
			}
		}
	}
}
