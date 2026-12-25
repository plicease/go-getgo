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
// place, so a failure leaves neither a partial root/VERSION nor a changed
// symlink.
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

	if _, err := os.Lstat(installPath); err == nil {
		if err := checkInstalled(installPath, version); err != nil {
			return fmt.Errorf("%s exists but is not a complete installation (%v); remove it and try again", installPath, err)
		}
		fmt.Printf("already have this version\n")
		// Leave a symlink alone that someone pointed at another version.
		if _, err := os.Lstat(link); errors.Is(err, fs.ErrNotExist) {
			return replaceSymlink(version, link)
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
	if err := checkInstalled(tree, version); err != nil {
		return fmt.Errorf("%s is not a Go %s distribution: %w", f.Filename, version, err)
	}

	if err := os.Rename(tree, installPath); err != nil {
		return err
	}
	if err := replaceSymlink(version, link); err != nil {
		return err
	}
	fmt.Printf("installed %s\n", installPath)
	return nil
}

// checkInstalled checks that dir looks like a complete Go of that version.
func checkInstalled(dir, version string) error {
	content, err := os.ReadFile(filepath.Join(dir, "VERSION"))
	if err != nil {
		return err
	}
	line, _, _ := strings.Cut(string(content), "\n")
	if got := strings.TrimSpace(line); got != "go"+version {
		return fmt.Errorf("VERSION is %q, not %q", got, "go"+version)
	}
	info, err := os.Stat(filepath.Join(dir, "bin", "go"))
	if err != nil {
		return err
	}
	if !info.Mode().IsRegular() {
		return fmt.Errorf("bin/go is not a file")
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
