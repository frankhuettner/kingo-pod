#!/bin/sh
# kingo's installer. Paste this line into a terminal:
#
#   curl -fsSL https://raw.githubusercontent.com/frankhuettner/kingo-pod/feature/kingo-2.0/install.sh | sh
#
# With a course, its address goes at the end (your teacher gives the line):
#
#   curl -fsSL …/install.sh | sh -s -- https://example.edu/abp-fmba-2027.kingo
#
# --next installs the next kingo before its release, to test it:
#
#   curl -fsSL …/install.sh | sh -s -- --next
#
# It puts kingo into ~/.local/bin, checks it against the SHA-256 below, and
# starts `kingo setup`, which asks a few questions. No admin password, and
# nothing outside your home folder. On Windows, run it in Ubuntu (WSL).
#
# scripts/stamp-install.sh writes the version and the sums of each release
# (scripts/release.sh): a release (until the first one, the newest
# pre-release) in the first block, a pre-release newer than it in the second
# (next). KINGO_INSTALL_FROM takes the files from elsewhere (the CI's own
# build); the sums below still decide.
set -eu

version="2.0.0-rc.7"
sha256_darwin_arm64="1e01d703ed3db02fdb58a3960cd2ab9cf770ca4ae2540dd05ab2e3bcb530623b"
sha256_darwin_amd64="52b43ca8acb8bc348ba9c605b08fb1e7104c052567cfe6c546fe83d67624d935"
sha256_linux_arm64="f0fc319b9d0aec3ac45387b274fee5ba2c2c7877711adebfca34914070a8248a"
sha256_linux_amd64="531644050a9e3a74dece8e93e329f1d48286d3cbe9c76e460da204788d6cf4a9"
next=""
next_sha256_darwin_arm64=""
next_sha256_darwin_amd64=""
next_sha256_linux_arm64=""
next_sha256_linux_amd64=""

die() {
	printf 'kingo installer: %s\n' "$*" >&2
	exit 1
}

# The course's address, if the line has one (curl … | sh -s -- <address>):
# kingo setup gets it as one argument and checks it; nothing here runs it.
course=
sums=sha256
for arg in "$@"; do
	case $arg in
	--next)
		if [ -n "$next" ]; then
			version=$next
			sums=next_sha256
		else
			printf 'There is no kingo before its release now, so this is the release.\n'
		fi
		;;
	*) course=$arg ;;
	esac
done

[ -n "$version" ] || die "this kingo has no release yet; nothing was installed. Ask your teacher for the line to use."
# With sudo, kingo's files in your home folder would belong to root, and
# kingo would fail for you later.
[ "$(id -u)" != 0 ] || die "run the line without sudo: kingo installs into your home folder and needs no admin password."

case "$(uname -s)" in
Darwin) os=darwin ;;
Linux) os=linux ;;
*) die "kingo runs on a Mac and on Linux (on Windows: in Ubuntu, WSL). This is $(uname -s)." ;;
esac
case "$(uname -m)" in
arm64 | aarch64) arch=arm64 ;;
x86_64 | amd64) arch=amd64 ;;
*) die "kingo has no program for $(uname -m)." ;;
esac
# A terminal under Rosetta on a Mac with Apple silicon says x86_64.
if [ "$os" = darwin ] && [ "$arch" = amd64 ] && [ "$(sysctl -n sysctl.proc_translated 2>/dev/null || true)" = 1 ]; then
	arch=arm64
fi
eval "want=\$${sums}_${os}_${arch}"
from=${KINGO_INSTALL_FROM:-https://github.com/frankhuettner/kingo-pod/releases/download/v$version}

bin="$HOME/.local/bin"
mkdir -p "$bin"
tmp=$(mktemp "$bin/.kingo-download.XXXXXX")
trap 'rm -f "$tmp"' EXIT
trap 'exit 1' INT TERM HUP

printf 'Getting kingo %s …\n' "$version"
if command -v curl >/dev/null 2>&1; then
	curl -fsSL --retry 2 -o "$tmp" "$from/kingo-$os-$arch" ||
		die "the download did not work, and nothing was installed. Check the internet connection, then paste the line again."
elif command -v wget >/dev/null 2>&1; then
	wget -q -O "$tmp" "$from/kingo-$os-$arch" ||
		die "the download did not work, and nothing was installed. Check the internet connection, then paste the line again."
else
	die "kingo needs curl or wget to download itself. On Ubuntu: sudo apt install curl"
fi
if command -v sha256sum >/dev/null 2>&1; then
	got=$(sha256sum "$tmp" | cut -d ' ' -f 1)
else
	got=$(shasum -a 256 "$tmp" | cut -d ' ' -f 1)
fi
[ "$got" = "$want" ] ||
	die "the download is not the kingo $version it should be, so nothing was installed. Paste the line again; if you see this again, send this line to your teacher: SHA-256 $got"
chmod 755 "$tmp"
mv -f "$tmp" "$bin/kingo"
trap - EXIT
printf '✓ kingo %s is in ~/.local/bin.\n\n' "$version"

# kingo setup asks in the terminal, also when this script came through a
# pipe (curl … | sh), whose input is the script itself.
if (exec </dev/tty) 2>/dev/null; then
	exec "$bin/kingo" setup ${course:+--course "$course"} </dev/tty
fi
exec "$bin/kingo" setup ${course:+--course "$course"}
