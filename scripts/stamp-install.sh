#!/bin/sh
# Writes the version and the SHA-256 of a build into a copy of install.sh:
#   scripts/stamp-install.sh <dist> <install.sh> <out>
# <dist> is what scripts/build.sh made (VERSION, SHA256SUMS). The release
# writes install.sh itself; the CI writes a copy for its own build.
set -eu
dist=$1
in=$2
out=$3
version=$(cat "$dist/VERSION")
sum() {
	s=$(awk -v f="kingo-$1" '$2 == f || $2 == "*" f { print $1 }' "$dist/SHA256SUMS")
	[ ${#s} = 64 ] || {
		echo "stamp-install: no SHA-256 for kingo-$1 in $dist/SHA256SUMS" >&2
		exit 1
	}
	printf '%s' "$s"
}
# each on its own line, so that a missing sum stops the script (set -e)
da=$(sum darwin-arm64)
dx=$(sum darwin-amd64)
la=$(sum linux-arm64)
lx=$(sum linux-amd64)
tmp=$(mktemp "$out.XXXXXX")
sed \
	-e "s/^version=.*/version=\"$version\"/" \
	-e "s/^sha256_darwin_arm64=.*/sha256_darwin_arm64=\"$da\"/" \
	-e "s/^sha256_darwin_amd64=.*/sha256_darwin_amd64=\"$dx\"/" \
	-e "s/^sha256_linux_arm64=.*/sha256_linux_arm64=\"$la\"/" \
	-e "s/^sha256_linux_amd64=.*/sha256_linux_amd64=\"$lx\"/" \
	"$in" >"$tmp"
chmod 755 "$tmp"
mv -f "$tmp" "$out"
