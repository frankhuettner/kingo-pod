#!/bin/sh
# kingo's installer. Paste this line into a terminal:
#
#   curl -fsSL https://raw.githubusercontent.com/frankhuettner/kingo-pod/feature/kingo-2.0/install.sh | sh
#
# It puts kingo into ~/.local/bin, checks it against the SHA-256 below, and
# starts `kingo setup`, which asks a few questions. No admin password, and
# nothing outside your home folder. On Windows, run it in Ubuntu (WSL).
#
# scripts/stamp-install.sh writes the version and the sums of each release
# (scripts/release.sh). KINGO_INSTALL_FROM takes the files from elsewhere
# (the CI's own build); the sums below still decide.
set -eu

version="2.0.0-rc.1"
sha256_darwin_arm64="00bda79f3c6afaddb10f2f40ef0201ab762598f5320b4265e2472272fdf84d7f"
sha256_darwin_amd64="71134c8db7e7198c56382866892bc7d58726d5248a17033b1498100c9044ade4"
sha256_linux_arm64="1b86356d265f68e321c7041c0ef048dc486523244a65f9f44399f4e3facbfd9d"
sha256_linux_amd64="00cb642f34ecbb658c4efeda3d3c0c76ad4d072ab5df4a8e101ef5171fe4eadd"

die() {
	printf 'kingo installer: %s\n' "$*" >&2
	exit 1
}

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
eval "want=\$sha256_${os}_${arch}"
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
	exec "$bin/kingo" setup </dev/tty
fi
exec "$bin/kingo" setup
