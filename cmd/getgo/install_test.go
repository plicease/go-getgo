package main

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

type entry struct {
	name, body string
	mode       int64
}

// tarball returns a .tar.gz of entries; a name ending in / is a directory.
func tarball(t *testing.T, entries ...entry) []byte {
	t.Helper()
	var buf bytes.Buffer
	zw := gzip.NewWriter(&buf)
	tw := tar.NewWriter(zw)
	for _, e := range entries {
		hdr := &tar.Header{Typeflag: tar.TypeReg, Name: e.name, Mode: e.mode, Size: int64(len(e.body))}
		if strings.HasSuffix(e.name, "/") {
			hdr.Typeflag = tar.TypeDir
		}
		if err := tw.WriteHeader(hdr); err != nil {
			t.Fatal(err)
		}
		if _, err := tw.Write([]byte(e.body)); err != nil {
			t.Fatal(err)
		}
	}
	if err := tw.Close(); err != nil {
		t.Fatal(err)
	}
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

// distribution returns the archive of a small but complete Go.
func distribution(t *testing.T, version string) []byte {
	return tarball(t,
		entry{"go/VERSION", "go" + version + "\ntime 2026-01-01T00:00:00Z\n", 0644},
		entry{"go/bin/", "", 0755},
		entry{"go/bin/go", "#!/bin/sh\n", 0755},
	)
}

// site is a download page offering one release for linux/amd64.
type site struct {
	version string
	archive []byte
	sha256  string // of archive if empty
	index   string // the index itself, instead of one made from the above
	status  int    // of archive downloads, if not 200
	fetched int    // archives requested

	base *url.URL
	root string
}

func newSite(t *testing.T, version string) *site {
	s := &site{version: version, archive: distribution(t, version), root: filepath.Join(t.TempDir(), "opt", "go")}
	srv := httptest.NewServer(s)
	t.Cleanup(srv.Close)
	base, err := url.Parse(srv.URL + "/dl/")
	if err != nil {
		t.Fatal(err)
	}
	s.base = base
	return s
}

func (s *site) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	filename := "go" + s.version + ".linux-amd64.tar.gz"
	switch {
	case r.URL.Path == "/dl/" && r.URL.RawQuery == "mode=json":
		if s.index != "" {
			w.Write([]byte(s.index))
			return
		}
		sum := s.sha256
		if sum == "" {
			b := sha256.Sum256(s.archive)
			sum = hex.EncodeToString(b[:])
		}
		json.NewEncoder(w).Encode([]release{{Version: "go" + s.version, Stable: true, Files: []file{
			{Filename: filename, OS: "linux", Arch: "amd64", SHA256: sum, Kind: "archive"},
		}}})
	case r.URL.Path == "/dl/"+filename:
		s.fetched++
		if s.status != 0 {
			w.WriteHeader(s.status)
		}
		w.Write(s.archive)
	default:
		http.NotFound(w, r)
	}
}

func (s *site) install() error { return install(s.base, s.root, "linux", "amd64") }

// check checks that root holds exactly these versions, complete, and that
// .path points at current (or does not exist, if current is empty).
func (s *site) check(t *testing.T, current string, versions ...string) {
	t.Helper()
	want := map[string]bool{}
	if current != "" {
		want[".path"] = true
		if got, err := os.Readlink(filepath.Join(s.root, ".path")); err != nil || got != current {
			t.Errorf(".path points at %q (%v), want %q", got, err, current)
		}
	}
	for _, v := range versions {
		want[v] = true
		dir := filepath.Join(s.root, v)
		if err := checkInstalled(dir, v); err != nil {
			t.Errorf("%s: %v", v, err)
		}
		for name, mode := range map[string]os.FileMode{"": 0755, "bin/go": 0755, "VERSION": 0644} {
			if info, err := os.Stat(filepath.Join(dir, name)); err != nil {
				t.Error(err)
			} else if info.Mode().Perm() != mode {
				t.Errorf("%s/%s has mode %v, want %v", v, name, info.Mode().Perm(), mode)
			}
		}
	}
	entries, err := os.ReadDir(s.root)
	if err != nil && !os.IsNotExist(err) {
		t.Fatal(err)
	}
	for _, e := range entries {
		if !want[e.Name()] {
			t.Errorf("unexpected %s left behind", e.Name())
		}
	}
}

func TestInstall(t *testing.T) {
	s := newSite(t, "1.98.1")
	step := func(fetched int, current string, versions ...string) {
		t.Helper()
		if err := s.install(); err != nil {
			t.Fatal(err)
		}
		s.check(t, current, versions...)
		if s.fetched != fetched {
			t.Errorf("fetched %d archives, want %d", s.fetched, fetched)
		}
	}
	step(1, "1.98.1", "1.98.1")
	// Already installed: nothing is downloaded.
	step(1, "1.98.1", "1.98.1")

	// A newer version is installed beside the old one, and becomes current.
	s.version, s.archive = "1.99.0", distribution(t, "1.99.0")
	step(2, "1.99.0", "1.98.1", "1.99.0")

	// A symlink someone pointed elsewhere is kept; a missing one is made.
	link := filepath.Join(s.root, ".path")
	if err := replaceSymlink("1.98.1", link); err != nil {
		t.Fatal(err)
	}
	step(2, "1.98.1", "1.98.1", "1.99.0")
	if err := os.Remove(link); err != nil {
		t.Fatal(err)
	}
	step(2, "1.99.0", "1.98.1", "1.99.0")
}

func TestInstallFailures(t *testing.T) {
	good := distribution(t, "1.99.0")

	for _, tt := range []struct {
		name  string
		setup func(s *site)
		want  string
	}{
		{"checksum mismatch", func(s *site) { s.sha256 = strings.Repeat("0", 64) }, "but the index says"},
		{"download error", func(s *site) { s.status = 500 }, "500"},
		{"index is HTML", func(s *site) { s.index = "<!DOCTYPE html>" }, "malformed index"},
		{"index is truncated", func(s *site) { s.index = `[{"version":"go1.99.0",` }, "malformed index"},
		{"not an archive", func(s *site) { s.archive = []byte("hello") }, "extracting"},
		{"truncated archive", func(s *site) { s.archive = good[:len(good)/2] }, "extracting"},
		{"path outside go/", func(s *site) { s.archive = tarball(t, entry{"go/../../evil", "x", 0644}) }, "not under go/"},
		{"wrong version inside", func(s *site) { s.archive = distribution(t, "1.98.9") }, "not a Go 1.99.0 distribution"},
		{"no go command inside", func(s *site) { s.archive = tarball(t, entry{"go/VERSION", "go1.99.0\n", 0644}) }, "not a Go 1.99.0 distribution"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			s := newSite(t, "1.98.1")
			if err := s.install(); err != nil {
				t.Fatal(err)
			}
			s.version, s.archive = "1.99.0", good
			tt.setup(s)
			err := s.install()
			if err == nil || !strings.Contains(err.Error(), tt.want) {
				t.Errorf("error %v, want one containing %q", err, tt.want)
			}
			// The earlier installation is untouched, and still current.
			s.check(t, "1.98.1", "1.98.1")
		})
	}
}

func TestIncompleteInstallation(t *testing.T) {
	s := newSite(t, "1.99.0")
	partial := filepath.Join(s.root, "1.99.0")
	if err := os.MkdirAll(partial, 0755); err != nil {
		t.Fatal(err)
	}
	err := s.install()
	if err == nil || !strings.Contains(err.Error(), "not a complete installation") {
		t.Errorf("error %v, want one about an incomplete installation", err)
	}
	if _, err := os.Lstat(filepath.Join(s.root, ".path")); !os.IsNotExist(err) {
		t.Errorf(".path was created (%v)", err)
	}
	if s.fetched != 0 {
		t.Error("the archive was downloaded")
	}
}
