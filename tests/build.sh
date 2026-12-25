#!/bin/sh
#
# Check what scripts/build left in bin/: exactly the release assets, each
# for its platform, matching SHA256SUMS, and reporting VERSION.
#
# usage: tests/build.sh VERSION
# Runs the linux-amd64 binary, so it needs that platform.

set -eu

die() { echo "FAIL: $*" >&2; exit 1; }

version=${1:?usage: tests/build.sh VERSION}
cd "$(dirname "$0")/../bin"

[ "$(LC_ALL=C ls | xargs)" = "SHA256SUMS getgo-darwin-amd64 getgo-darwin-arm64 getgo-linux-amd64 getgo-linux-arm64" ] ||
    die "unexpected files in bin: $(ls | xargs)"

sha256sum -c SHA256SUMS
[ "$(wc -l < SHA256SUMS)" -eq 4 ] || die "SHA256SUMS does not list 4 files"

for f in getgo-*; do
    target=${f#getgo-}
    info=$(go version -m "$f")
    for want in "GOOS=${target%-*}" "GOARCH=${target#*-}"; do
        printf '%s\n' "$info" | grep -q "$want\$" || die "$f is not $want"
    done
done

out=$(./getgo-linux-amd64 --version)
[ "$out" = "getgo $version" ] || die "--version printed '$out', not 'getgo $version'"

echo "bin/ is good"
