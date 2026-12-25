package main

import (
	"os"
	"os/exec"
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
