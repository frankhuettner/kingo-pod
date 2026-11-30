#!/bin/sh
# Builds kingo for the four platforms of the class into dist/, with a
# SHA256SUMS file. The version comes from VERSION.
#
#   scripts/build.sh [<folder> [<version>]]
#
# names another folder and version: the CI's newer kingo for the test of
# kingo update. A release builds without them.
#
# Go signs the macOS programs itself, ad hoc, also when built on Linux
# (src/cmd/link/internal/ld/macho.go: "machoCodeSign code-signs Mach-O file
# fname with an ad-hoc signature"). Apple silicon needs that signature.
#
# The same source gives the same programs, on any computer with the same Go
# (-trimpath; -buildvcs=false: no commit in the program). So the release
# can build again and check the sums in install.sh.
set -eu
case ${1:-} in
"") out= ;;
/*) out=$1 ;;
*) out=$PWD/$1 ;;
esac
cd "$(dirname "$0")/.."
out=${out:-$PWD/dist}
version=${2:-$(cat VERSION)}
# exactly the Go of go.mod, and nothing from the shell that changes the code
GOTOOLCHAIN=go$(sed -n 's/^go //p' go.mod)
export GOTOOLCHAIN
unset GOFLAGS GOAMD64 GOARM64 GOEXPERIMENT GOARM
mkdir -p "$out"
# only what this script writes
rm -f "$out/kingo-darwin-arm64" "$out/kingo-darwin-amd64" "$out/kingo-linux-arm64" "$out/kingo-linux-amd64" "$out/SHA256SUMS" "$out/VERSION"
for target in darwin/arm64 darwin/amd64 linux/arm64 linux/amd64; do
	os=${target%/*}
	arch=${target#*/}
	CGO_ENABLED=0 GOOS=$os GOARCH=$arch go build -trimpath -buildvcs=false \
		-ldflags "-s -w -X github.com/frankhuettner/kingo-pod/v2/internal/version.Version=$version" \
		-o "$out/kingo-$os-$arch" ./cmd/kingo
done
echo "$version" >"$out/VERSION"
cd "$out"
if command -v sha256sum >/dev/null 2>&1; then
	sha256sum kingo-* >SHA256SUMS
else
	shasum -a 256 kingo-* >SHA256SUMS
fi
cat SHA256SUMS
