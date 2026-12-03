#!/bin/sh
# Writes the version and the SHA-256 of a build into a copy of install.sh:
#   scripts/stamp-install.sh <dist> <install.sh> <out>
# <dist> is what scripts/build.sh made (VERSION, SHA256SUMS). The release
# writes install.sh itself; the CI writes a copy for its own build.
#
# A release goes into the first block and empties the second (next). A
# pre-release goes into next while the first block holds a release, else
# into the first: until the first release, kingo 2.0.0-rc.1 to rc.6, which
# read only the first block, get each pre-release (step 5, part 5b).
# Stamping the same build again changes nothing (kingo2-release.yml).
set -eu
dist=$1
in=$2
out=$3
version=$(cat "$dist/VERSION")
first=$(sed -n 's/^version="\(.*\)"$/\1/p' "$in")
block=
case $version in
*-*) case $first in
	"" | *-*) ;;
	*) block=next_ ;;
	esac ;;
esac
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
if [ -n "$block" ]; then
	name=next
else
	name=version
fi
tmp=$(mktemp "$out.XXXXXX")
sed \
	-e "s/^$name=.*/$name=\"$version\"/" \
	-e "s/^${block}sha256_darwin_arm64=.*/${block}sha256_darwin_arm64=\"$da\"/" \
	-e "s/^${block}sha256_darwin_amd64=.*/${block}sha256_darwin_amd64=\"$dx\"/" \
	-e "s/^${block}sha256_linux_arm64=.*/${block}sha256_linux_arm64=\"$la\"/" \
	-e "s/^${block}sha256_linux_amd64=.*/${block}sha256_linux_amd64=\"$lx\"/" \
	"$in" >"$tmp"
# a release empties next: an older pre-release is no next
case $version in
*-*) ;;
*)
	sed -e 's/^next=.*/next=""/' -e 's/^next_sha256_\([a-z0-9_]*\)=.*/next_sha256_\1=""/' "$tmp" >"$tmp.next"
	mv -f "$tmp.next" "$tmp"
	;;
esac
chmod 755 "$tmp"
mv -f "$tmp" "$out"
