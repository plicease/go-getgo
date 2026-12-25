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

// goEntries returns a small but complete Go for linux/amd64, in the order of
// Go's own archives.
func goEntries(version string) []entry {
	return []entry{
		{"go/VERSION", "go" + version + "\ntime 2026-01-01T00:00:00Z\n", 0644},
		{"go/bin/", "", 0755},
		{"go/bin/go", "x", 0755},
		{"go/bin/gofmt", "x", 0755},
		{"go/pkg/tool/linux_amd64/asm", "x", 0755},
		{"go/pkg/tool/linux_amd64/compile", "x", 0755},
		{"go/pkg/tool/linux_amd64/link", "x", 0755},
		{"go/src/fmt/print.go", "x", 0644},
		{"go/src/runtime/proc.go", "x", 0644},
		{"go/src/unsafe/unsafe.go", "x", 0644},
		{"go/test/zerosize.go", "x", 0644},
	}
}

func distribution(t *testing.T, version string) []byte {
	return tarball(t, goEntries(version)...)
}

// site is a download page offering one release for linux/amd64.
type site struct {
	version string
	archive []byte
	sha256  string // of archive if empty
	index   string // the index itself, instead of one made from the above
	status  int    // of archive downloads, if not 200
	fetched int    // archives requested
	onFetch func() // called for each, if set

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
		if s.onFetch != nil {
			s.onFetch()
		}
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
		if err := checkInstalled(dir, v, "linux", "amd64"); err != nil {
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

	// So is one that names a version that is gone.
	if err := replaceSymlink("1.97.0", link); err != nil {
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
		{"index has trailing garbage", func(s *site) { s.index = "[] garbage" }, "malformed index"},
		{"index has a second value", func(s *site) { s.index = "[] []" }, "malformed index"},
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

// TestLinkNotSymlink checks that a .path that is not a symlink is refused, and
// kept, whether or not the version is installed already.
func TestLinkNotSymlink(t *testing.T) {
	for _, installed := range []bool{false, true} {
		s := newSite(t, "1.99.0")
		link := filepath.Join(s.root, ".path")
		if installed {
			if err := s.install(); err != nil {
				t.Fatal(err)
			}
			if err := os.Remove(link); err != nil {
				t.Fatal(err)
			}
		}
		if err := os.MkdirAll(link, 0755); err != nil {
			t.Fatal(err)
		}
		before := s.fetched

		for run := 1; run <= 2; run++ {
			err := s.install()
			if err == nil || !strings.Contains(err.Error(), "is not a symlink") {
				t.Errorf("installed %v, run %d: error %v, want one about .path", installed, run, err)
			}
		}
		if s.fetched != before {
			t.Errorf("installed %v: the archive was downloaded", installed)
		}
		if info, err := os.Lstat(link); err != nil || !info.IsDir() {
			t.Errorf("installed %v: .path was replaced (%v)", installed, err)
		}
		if got := pathExists(t, filepath.Join(s.root, "1.99.0")); got != installed {
			t.Errorf("installed %v: 1.99.0 exists: %v", installed, got)
		}
	}
}

// TestActivationFailure makes replacing the symlink fail after the checks, by
// putting a directory in its place during the download.
func TestActivationFailure(t *testing.T) {
	s := newSite(t, "1.99.0")
	link := filepath.Join(s.root, ".path")
	s.onFetch = func() {
		if err := os.Mkdir(link, 0755); err != nil {
			t.Error(err)
		}
	}
	if err := s.install(); err == nil || !strings.Contains(err.Error(), "not installed") {
		t.Errorf("error %v, want one saying it is not installed", err)
	}
	if pathExists(t, filepath.Join(s.root, "1.99.0")) {
		t.Error("1.99.0 was left behind")
	}

	// Once that is out of the way, the next run installs it.
	s.onFetch = nil
	if err := os.Remove(link); err != nil {
		t.Fatal(err)
	}
	if err := s.install(); err != nil {
		t.Fatal(err)
	}
	s.check(t, "1.99.0", "1.99.0")
}

func pathExists(t *testing.T, name string) bool {
	t.Helper()
	_, err := os.Lstat(name)
	if err != nil && !os.IsNotExist(err) {
		t.Fatal(err)
	}
	return err == nil
}

// TestIncompleteInstallation checks that directories left by an interrupted
// getgo before 0.2.0, or damaged since, do not count as installed.
func TestIncompleteInstallation(t *testing.T) {
	all := goEntries("1.99.0")

	// refused writes entries as 1.99.0 and checks that install refuses it.
	refused := func(name string, entries []entry) {
		t.Run(name, func(t *testing.T) {
			s := newSite(t, "1.99.0")
			dir := filepath.Join(s.root, "1.99.0")
			if err := os.MkdirAll(dir, 0755); err != nil {
				t.Fatal(err)
			}
			archive := filepath.Join(t.TempDir(), "archive")
			if err := os.WriteFile(archive, tarball(t, entries...), 0644); err != nil {
				t.Fatal(err)
			}
			if err := extract(archive, dir); err != nil {
				t.Fatal(err)
			}

			err := s.install()
			if err == nil || !strings.Contains(err.Error(), "not a complete installation") {
				t.Errorf("error %v, want one about an incomplete installation", err)
			}
			if pathExists(t, filepath.Join(s.root, ".path")) {
				t.Error(".path was created")
			}
			if s.fetched != 0 {
				t.Error("the archive was downloaded")
			}
		})
	}

	// Interrupted before each entry of the archive.
	for i, e := range all {
		refused("stopped before "+e.name, all[:i])
	}
	for i, e := range all {
		if strings.HasSuffix(e.name, "/") {
			continue
		}
		change := func(e entry) []entry {
			entries := append([]entry(nil), all...)
			entries[i] = e
			return entries
		}
		refused("without "+e.name, append(append([]entry(nil), all[:i]...), all[i+1:]...))
		if !strings.HasPrefix(e.name, "go/test/") {
			refused("empty "+e.name, change(entry{e.name, "", e.mode}))
		}
		if e.mode == 0755 {
			refused("not executable "+e.name, change(entry{e.name, e.body, 0644}))
		}
	}
}
