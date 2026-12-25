package main

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// TestMain runs main itself when GETGO_TEST_MAIN is set, so that tests can
// run this binary as getgo.
func TestMain(m *testing.M) {
	if os.Getenv("GETGO_TEST_MAIN") != "" {
		main()
		return
	}
	os.Exit(m.Run())
}

func TestVersionFlag(t *testing.T) {
	home := t.TempDir()
	cmd := exec.Command(os.Args[0], "--version")
	// An unreachable proxy, so an attempt to download fails.
	cmd.Env = append(os.Environ(), "GETGO_TEST_MAIN=1", "HOME="+home,
		"HTTPS_PROXY=http://127.0.0.1:1")
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("getgo --version: %v\n%s", err, out)
	}
	if got, want := string(out), "getgo dev\n"; got != want {
		t.Errorf("getgo --version printed %q, want %q", got, want)
	}
	if entries, _ := os.ReadDir(home); len(entries) != 0 {
		t.Errorf("getgo --version created files: %v", entries)
	}
}

func TestInstallPath(t *testing.T) {
	t.Setenv("HOME", "/home/gopher")
	for filename, want := range map[string]string{
		"go1.21.0.linux-amd64.tar.gz":   "/home/gopher/opt/go/1.21.0",
		"go1.20.darwin-arm64.tar.gz":    "/home/gopher/opt/go/1.20",
		"go1.100.12.linux-arm64.tar.gz": "/home/gopher/opt/go/1.100.12",
	} {
		if got := installPath(filename); got != want {
			t.Errorf("installPath(%q) = %q, want %q", filename, got, want)
		}
	}
}

func TestLocalInstallPath(t *testing.T) {
	if got, want := localInstallPath("/opt/go/1.21.0", "go/bin/go"), "/opt/go/1.21.0/bin/go"; got != want {
		t.Errorf("got %q, want %q", got, want)
	}
}

func TestPathExists(t *testing.T) {
	dir := t.TempDir()
	if !pathExists(dir) {
		t.Errorf("%s should exist", dir)
	}
	if missing := filepath.Join(dir, "missing"); pathExists(missing) {
		t.Errorf("%s should not exist", missing)
	}
}

// archive returns a Go distribution whose VERSION file contains version.
func archive(t *testing.T, version string) []byte {
	t.Helper()
	var buf bytes.Buffer
	zw := gzip.NewWriter(&buf)
	tw := tar.NewWriter(zw)
	for _, f := range []struct {
		name, body string
		mode       int64
	}{
		{"go/VERSION", version, 0644},
		{"go/bin/go", "#!/bin/sh\n", 0755},
	} {
		hdr := &tar.Header{Typeflag: tar.TypeReg, Name: f.name, Mode: f.mode, Size: int64(len(f.body))}
		if err := tw.WriteHeader(hdr); err != nil {
			t.Fatal(err)
		}
		if _, err := tw.Write([]byte(f.body)); err != nil {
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

func TestInstall(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)

	// The newest version on the download page, and the archives fetched.
	newest := "1.98.1"
	var fetched []string

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/dl/" {
			for _, v := range []string{newest, "1.97.0"} {
				for _, suffix := range []string{"src.tar.gz", "plan9-mips.tar.gz", archiveSuffix()} {
					fmt.Fprintf(w, `<a class="download" href="/dl/go%s.%s">x</a>`, v, suffix)
				}
			}
			return
		}
		name := strings.TrimPrefix(r.URL.Path, "/dl/")
		fetched = append(fetched, name)
		v := strings.TrimSuffix(strings.TrimPrefix(name, "go"), "."+archiveSuffix())
		w.Write(archive(t, v))
	}))
	defer srv.Close()

	base, err := url.Parse(srv.URL + "/dl/")
	if err != nil {
		t.Fatal(err)
	}

	// check checks that version is installed and current, and that want
	// archives have been fetched so far.
	check := func(version string, want int) {
		t.Helper()
		root := filepath.Join(home, "opt", "go")
		if got, err := os.ReadFile(filepath.Join(root, version, "VERSION")); err != nil || string(got) != version {
			t.Errorf("VERSION of %s is %q (%v)", version, got, err)
		}
		if info, err := os.Stat(filepath.Join(root, version, "bin", "go")); err != nil {
			t.Error(err)
		} else if info.Mode().Perm() != 0755 {
			t.Errorf("bin/go has mode %v, want 0755", info.Mode().Perm())
		}
		if got, err := os.Readlink(filepath.Join(root, ".path")); err != nil || got != version {
			t.Errorf(".path points to %q (%v), want %q", got, err, version)
		}
		if len(fetched) != want {
			t.Errorf("fetched %v, want %d archives", fetched, want)
		}
	}

	install(base)
	check("1.98.1", 1)

	// Already installed: nothing is downloaded.
	install(base)
	check("1.98.1", 1)

	// A newer version is installed beside the old one, and becomes current.
	newest = "1.99.0"
	install(base)
	check("1.99.0", 2)
	if !pathExists(filepath.Join(home, "opt", "go", "1.98.1")) {
		t.Error("1.98.1 was removed")
	}
}
