package main

import (
	"flag"
	"fmt"
	"log"
	"net/url"
	"os"
	"path/filepath"
	"runtime"
)

// version is set at build time with -ldflags "-X main.version=..." (see
// scripts/build). Any other build is a development build.
var version = "dev"

func main() {
	showVersion := flag.Bool("version", false, "print the version and exit")
	flag.Parse()

	if *showVersion {
		fmt.Printf("getgo %s\n", version)
		return
	}

	base, err := url.Parse("https://go.dev/dl/")
	if err != nil {
		log.Fatal(err)
	}

	home, err := os.UserHomeDir()
	if err != nil {
		log.Fatal(err)
	}

	if err := install(base, filepath.Join(home, "opt", "go"), runtime.GOOS, runtime.GOARCH); err != nil {
		log.Fatal(err)
	}
}
