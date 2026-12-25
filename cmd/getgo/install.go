package main

import (
	"archive/tar"
	"compress/gzip"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net/http"
	"net/url"
	"os"
	"path"
	"path/filepath"
	"strings"
)

// install installs the newest stable Go listed at base for goos and goarch
// as root/VERSION, unless it is already there, and points the symlink
// root/.path at it.
//
// Everything is prepared in a temporary directory in root and renamed into
// place. If the symlink cannot be replaced the new version is removed again,
// so a failure leaves neither root/VERSION nor a changed symlink, and the next
// run starts over.
func install(base *url.URL, root, goos, goarch string) error {
	releases, err := fetchIndex(base)
	if err != nil {
		return err
	}
	version, f, err := latest(releases, goos, goarch)
	if err != nil {
		return err
	}
	fmt.Printf("filename = %s\n", f.Filename)

	installPath := filepath.Join(root, version)
	link := filepath.Join(root, ".path")

	if err := checkLink(link); err != nil {
		return err
	}

	if _, err := os.Lstat(installPath); err == nil {
		if err := checkInstalled(installPath, version, goos, goarch); err != nil {
			return fmt.Errorf("%s exists but is not a complete installation (%v); remove it and try again", installPath, err)
		}
		fmt.Printf("already have this version\n")
		// Make the symlink if it is missing or names something that is gone.
		if _, err := os.Stat(link); errors.Is(err, fs.ErrNotExist) {
			return replaceSymlink(version, link)
		} else if err != nil {
			return err
		}
		// Otherwise leave it alone: someone may have chosen another version.
		if target, err := os.Readlink(link); err != nil {
			return err
		} else if filepath.Base(target) != version {
			fmt.Printf("%s points at %s, not %s; leaving it\n", link, target, version)
		}
		return nil
	} else if !errors.Is(err, fs.ErrNotExist) {
		return err
	}

	if err := os.MkdirAll(root, 0755); err != nil {
		return err
	}
	tmp, err := os.MkdirTemp(root, ".getgo-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(tmp)

	archive := filepath.Join(tmp, "archive")
	if err := download(base.ResolveReference(&url.URL{Path: f.Filename}), archive, f.SHA256); err != nil {
		return err
	}
	tree := filepath.Join(tmp, "go")
	if err := extract(archive, tree); err != nil {
		return fmt.Errorf("extracting %s: %w", f.Filename, err)
	}
	if err := checkInstalled(tree, version, goos, goarch); err != nil {
		return fmt.Errorf("%s is not a Go %s distribution: %w", f.Filename, version, err)
	}

	if err := os.Rename(tree, installPath); err != nil {
		return err
	}
	if err := replaceSymlink(version, link); err != nil {
		// Back into tmp, which is removed on return.
		if undo := os.Rename(installPath, tree); undo != nil {
			return fmt.Errorf("%w; also cannot undo the installation, remove %s: %v", err, installPath, undo)
		}
		return fmt.Errorf("not installed: %w", err)
	}
	fmt.Printf("installed %s\n", installPath)
	return nil
}

// checkLink checks that link is a symlink or does not exist, so that getgo
// never replaces anything else.
func checkLink(link string) error {
	info, err := os.Lstat(link)
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	if info.Mode()&fs.ModeSymlink == 0 {
		return fmt.Errorf("%s is not a symlink; move it away and try again", link)
	}
	return nil
}

// checkInstalled checks that dir is a complete Go of that version.
//
// Before 0.2.0 getgo unpacked archives in place, so an interrupted run left
// the first part of one. Go's archives are sorted by name: VERSION and bin/
// come early, then pkg/ and src/, and test/ comes last. So if test/ has
// anything in it, all that is needed to build was unpacked before it.
func checkInstalled(dir, version, goos, goarch string) error {
	content, err := os.ReadFile(filepath.Join(dir, "VERSION"))
	if err != nil {
		return err
	}
	line, _, _ := strings.Cut(string(content), "\n")
	if got := strings.TrimSpace(line); got != "go"+version {
		return fmt.Errorf("VERSION is %q, not %q", got, "go"+version)
	}

	tools := "pkg/tool/" + goos + "_" + goarch + "/"
	for _, f := range []struct {
		name       string
		executable bool
	}{
		{"bin/go", true},
		{"bin/gofmt", true},
		{tools + "asm", true},
		{tools + "compile", true},
		{tools + "link", true},
		{"src/fmt/print.go", false},
		{"src/runtime/proc.go", false},
		{"src/unsafe/unsafe.go", false},
	} {
		info, err := os.Stat(filepath.Join(dir, filepath.FromSlash(f.name)))
		if err != nil {
			return err
		}
		if !info.Mode().IsRegular() || info.Size() == 0 {
			return fmt.Errorf("%s is empty or not a file", f.name)
		}
		if f.executable && info.Mode().Perm()&0111 == 0 {
			return fmt.Errorf("%s is not executable", f.name)
		}
	}

	entries, err := os.ReadDir(filepath.Join(dir, "test"))
	if err != nil {
		return err
	}
	if len(entries) == 0 {
		return fmt.Errorf("test is empty")
	}
	return nil
}

// download saves u as name, and fails unless its SHA-256 is want.
func download(u *url.URL, name, want string) error {
	res, err := http.Get(u.String())
	if err != nil {
		return err
	}
	defer res.Body.Close()

	if res.StatusCode != http.StatusOK {
		return fmt.Errorf("fetching %s: %s", u, res.Status)
	}

	out, err := os.Create(name)
	if err != nil {
		return err
	}
	defer out.Close()

	hash := sha256.New()
	if _, err := io.Copy(io.MultiWriter(out, hash), res.Body); err != nil {
		return fmt.Errorf("downloading %s: %w", u, err)
	}
	if got := hex.EncodeToString(hash.Sum(nil)); got != want {
		return fmt.Errorf("%s has SHA-256 %s, but the index says %s", u, got, want)
	}
	return out.Close()
}

// extract unpacks a .tar.gz whose entries are all under go/ as dir.
func extract(archive, dir string) error {
	in, err := os.Open(archive)
	if err != nil {
		return err
	}
	defer in.Close()

	zr, err := gzip.NewReader(in)
	if err != nil {
		return err
	}
	defer zr.Close()

	tr := tar.NewReader(zr)
	for {
		hdr, err := tr.Next()
		if err == io.EOF {
			return nil
		}
		if err != nil {
			return err
		}

		// Clean resolves any "..", so what is left under go/ stays there.
		name := path.Clean(hdr.Name)
		if name != "go" && !strings.HasPrefix(name, "go/") {
			return fmt.Errorf("%q is not under go/", hdr.Name)
		}
		target := filepath.Join(dir, filepath.FromSlash(strings.TrimPrefix(name, "go")))

		switch hdr.Typeflag {
		case tar.TypeDir:
			if err := os.MkdirAll(target, 0755); err != nil {
				return err
			}
		case tar.TypeReg:
			if err := os.MkdirAll(filepath.Dir(target), 0755); err != nil {
				return err
			}
			if err := writeFile(target, tr, hdr.FileInfo().Mode().Perm()); err != nil {
				return err
			}
		default:
			return fmt.Errorf("unknown type %q for %s", hdr.Typeflag, hdr.Name)
		}
	}
}

// writeFile writes r to a new file with exactly this mode.
func writeFile(name string, r io.Reader, mode fs.FileMode) error {
	out, err := os.OpenFile(name, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
	if err != nil {
		return err
	}
	defer out.Close()

	if _, err := io.Copy(out, r); err != nil {
		return fmt.Errorf("writing %s: %w", name, err)
	}
	if err := out.Chmod(mode); err != nil {
		return err
	}
	return out.Close()
}

// replaceSymlink makes link a symlink to target, replacing an existing
// symlink in one step.
func replaceSymlink(target, link string) error {
	tmp, err := os.MkdirTemp(filepath.Dir(link), ".getgo-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(tmp)

	next := filepath.Join(tmp, "link")
	if err := os.Symlink(target, next); err != nil {
		return err
	}
	return os.Rename(next, link)
}
