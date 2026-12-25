package main

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"
)

// release and file are the parts getgo uses of the index at
// https://go.dev/dl/?mode=json, which is documented at
// https://pkg.go.dev/golang.org/x/website/internal/dl.
type release struct {
	Version string `json:"version"` // such as "go1.21.0"
	Stable  bool   `json:"stable"`
	Files   []file `json:"files"`
}

type file struct {
	Filename string `json:"filename"`
	OS       string `json:"os"`
	Arch     string `json:"arch"`
	SHA256   string `json:"sha256"`
	Kind     string `json:"kind"` // "archive", "installer" or "source"
}

var (
	versionRE = regexp.MustCompile(`^go[0-9]+(\.[0-9]+)+$`)
	sha256RE  = regexp.MustCompile(`^[0-9a-f]{64}$`)
)

// fetchIndex fetches the index of the download page at base.
func fetchIndex(base *url.URL) ([]release, error) {
	u := *base
	u.RawQuery = "mode=json"

	res, err := http.Get(u.String())
	if err != nil {
		return nil, err
	}
	defer res.Body.Close()

	if res.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("fetching %s: %s", &u, res.Status)
	}

	data, err := io.ReadAll(res.Body)
	if err != nil {
		return nil, fmt.Errorf("fetching %s: %w", &u, err)
	}
	// Unlike a json.Decoder, Unmarshal rejects anything after the index.
	var releases []release
	if err := json.Unmarshal(data, &releases); err != nil {
		return nil, fmt.Errorf("malformed index at %s: %w", &u, err)
	}
	return releases, nil
}

// latest returns the version (without the "go" prefix) of the newest stable
// release, and its binary archive for goos and goarch.
func latest(releases []release, goos, goarch string) (string, file, error) {
	var newest *release
	for i := range releases {
		r := &releases[i]
		if !r.Stable {
			continue
		}
		// The version becomes a directory name, so it is checked strictly.
		if !versionRE.MatchString(r.Version) {
			return "", file{}, fmt.Errorf("malformed index: stable release with version %q", r.Version)
		}
		if newest == nil || newer(r.Version, newest.Version) {
			newest = r
		}
	}
	if newest == nil {
		return "", file{}, fmt.Errorf("no stable release in the index")
	}

	for _, f := range newest.Files {
		if f.Kind != "archive" || f.OS != goos || f.Arch != goarch {
			continue
		}
		if want := fmt.Sprintf("%s.%s-%s.tar.gz", newest.Version, goos, goarch); f.Filename != want {
			return "", file{}, fmt.Errorf("unsupported archive %q for %s/%s, expected %s", f.Filename, goos, goarch, want)
		}
		if !sha256RE.MatchString(f.SHA256) {
			return "", file{}, fmt.Errorf("malformed index: %s has SHA-256 %q", f.Filename, f.SHA256)
		}
		return strings.TrimPrefix(newest.Version, "go"), f, nil
	}
	return "", file{}, fmt.Errorf("%s has no binary archive for %s/%s", newest.Version, goos, goarch)
}

// newer reports whether version a is newer than b. Both match versionRE.
func newer(a, b string) bool {
	as := strings.Split(strings.TrimPrefix(a, "go"), ".")
	bs := strings.Split(strings.TrimPrefix(b, "go"), ".")
	for i := 0; i < len(as) && i < len(bs); i++ {
		x, _ := strconv.Atoi(as[i])
		y, _ := strconv.Atoi(bs[i])
		if x != y {
			return x > y
		}
	}
	return len(as) > len(bs)
}
