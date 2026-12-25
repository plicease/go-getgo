# getgo

Download the latest stable Go for this machine from
[go.dev/dl](https://go.dev/dl/) and install it in `~/opt/go/VERSION`. The
symlink `~/opt/go/.path` points at the version installed last, so put
`~/opt/go/.path/bin` in your `PATH`. Older versions are kept, and nothing is
downloaded if the latest version is already installed.

The version comes from Go's [JSON download index](https://go.dev/dl/?mode=json),
and the archive is checked against the SHA-256 listed there. If anything fails,
the installed versions and `.path` are left as they were.

    getgo              install the latest Go
    getgo --version    print getgo's version and exit

Binaries for Linux and macOS (amd64 and arm64) are attached to each
[release](https://github.com/plicease/go-getgo/releases), with their SHA-256
checksums in `SHA256SUMS`. To check the ones you downloaded:

    sha256sum --ignore-missing -c SHA256SUMS

## Building and testing

    go build -o getgo ./cmd/getgo    # for this machine
    scripts/build                    # all release targets, into bin/
    go test ./...
    tests/release.sh                 # the release scripts; needs jq

These builds report their version as `dev`. `scripts/build VERSION` builds
binaries that report `VERSION`, as the release does.

`.go-version` is the Go toolchain that CI and releases use. It, the `go`
directive in `go.mod` and getgo's own `VERSION` are independent.

## Changing `main`

`main` only changes by merging a pull request, and only once the `test` job of
`.github/workflows/ci.yml` passes: it runs the Go tests, builds and checks
every release binary, and tests the release scripts. This applies to
administrators too.

## Releasing

1. In a pull request, set `VERSION` to the new version: one line,
   `MAJOR.MINOR.PATCH`, without a `v`.
2. Merge it.

`.github/workflows/release.yml` then builds and tests the merge commit, tags it
`v<VERSION>` and publishes a GitHub release with the four binaries and
`SHA256SUMS`. Merges that leave a released `VERSION` unchanged release nothing.
Release runs are queued and handled one at a time, each for the `VERSION` of
its own merge, so there is no need to wait between version bumps.

**If a release fails,** re-run the failed jobs, or run the workflow by hand
while `VERSION` is still that version:

    gh workflow run release.yml --ref main

It adds only what is missing, building the tagged commit if the tag already
exists (which must be in `main`'s history). It never moves a tag or replaces an uploaded asset. It stops without
changing anything if it finds something a person should look at: a draft or
duplicate release, a release without its tag, a tag at another commit or outside `main`,
or an asset that is incomplete or differs from the new build. Delete the draft,
duplicate or bad asset, then run it again.
