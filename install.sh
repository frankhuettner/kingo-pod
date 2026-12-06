#!/bin/sh
# kingo-pod's installer. Paste this line into a terminal:
#
#   curl -fsSL https://raw.githubusercontent.com/frankhuettner/kingo-pod/feature/kingo-2.0/install.sh | sh
#
# With a course, its address goes at the end (your teacher gives the line):
#
#   curl -fsSL …/install.sh | sh -s -- https://example.edu/abp-fmba-2027.kp
#
# --next installs the next kingo-pod before its release, to test it:
#
#   curl -fsSL …/install.sh | sh -s -- --next
#
# It puts kingo-pod (the command kp) into ~/.local/bin, checks it against the SHA-256 below, and
# starts `kp setup`, which asks a few questions. No admin password, and
# nothing outside your home folder. On Windows, run it in Ubuntu (WSL).
#
# scripts/stamp-install.sh writes the version and the sums of each release
# (scripts/release.sh): a release (until the first one, the newest
# pre-release) in the first block, a pre-release newer than it in the second
# (next). KINGO_INSTALL_FROM takes the files from elsewhere (the CI's own
# build); the sums below still decide.
set -eu

version="2.0.0-rc.17"
sha256_darwin_arm64="b95eadce4359aff07d2eaf4041922b8ed6d780bbff294ceb740eb5a0c2cb9d2a"
sha256_darwin_amd64="fba29a49fcca53e98a124a1de4591083ef27e7d68ed07178f409801db8ed1f63"
sha256_linux_arm64="92aa198e8ba7166e46802a74db2f003b5a7fee68deebcb512b68bf3eec7cf308"
sha256_linux_amd64="933abd7963da3b4810607f896f109c3e6ea105d810a73592d24cd9c266e29485"
next=""
next_sha256_darwin_arm64=""
next_sha256_darwin_amd64=""
next_sha256_linux_arm64=""
next_sha256_linux_amd64=""

die() {
	printf 'kingo-pod installer: %s\n' "$*" >&2
	exit 1
}

# The course's address, if the line has one (curl … | sh -s -- <address>):
# kp setup gets it as one argument and checks it; nothing here runs it.
course=
sums=sha256
for arg in "$@"; do
	case $arg in
	--next)
		if [ -n "$next" ]; then
			version=$next
			sums=next_sha256
		else
			printf 'There is no kingo-pod before its release now, so this is the release.\n'
		fi
		;;
	-h | --help)
		printf 'The line installs kingo-pod (kp) into ~/.local/bin and starts kp setup.\n  sh -s -- <address>  also installs the course at that address\n  sh -s -- --next     takes the next kingo-pod before its release\n'
		exit 0
		;;
	-*) die "it knows the switches --next and --help, not $arg; nothing was installed. Check the line and paste it again." ;;
	*) course=$arg ;;
	esac
done

[ -n "$version" ] || die "this kingo-pod has no release yet; nothing was installed. Ask your teacher for the line to use."
# With sudo, kingo-pod's files in your home folder would belong to root, and
# kingo-pod would fail for you later.
[ "$(id -u)" != 0 ] || die "run the line without sudo: kingo-pod installs into your home folder and needs no admin password."

case "$(uname -s)" in
Darwin) os=darwin ;;
Linux) os=linux ;;
*) die "kingo-pod runs on a Mac and on Linux (on Windows: in Ubuntu, WSL). This is $(uname -s)." ;;
esac
case "$(uname -m)" in
arm64 | aarch64) arch=arm64 ;;
x86_64 | amd64) arch=amd64 ;;
*) die "kingo-pod has no program for $(uname -m)." ;;
esac
# A terminal under Rosetta on a Mac with Apple silicon says x86_64.
if [ "$os" = darwin ] && [ "$arch" = amd64 ] && [ "$(sysctl -n sysctl.proc_translated 2>/dev/null || true)" = 1 ]; then
	arch=arm64
fi
eval "want=\$${sums}_${os}_${arch}"
from=${KINGO_INSTALL_FROM:-https://github.com/frankhuettner/kingo-pod/releases/download/v$version}

bin="$HOME/.local/bin"
# A folder made with sudo belongs to root, and kp cannot go there.
if ! mkdir -p "$bin" 2>/dev/null || [ ! -w "$bin" ]; then
	where=$bin
	[ -d "$bin" ] || where=$(dirname "$bin")
	if [ -d "$where" ] && [ "$(ls -ld "$where" | awk '{print $3}')" != "$(id -un)" ]; then
		die "kingo-pod cannot write into ~/.local/bin, because $where belongs to another user (often root, after a line run with sudo). Give your folder back to you with: sudo chown -R \"\$(id -un)\" ~/.local  and paste the line again."
	fi
	die "kingo-pod cannot write into ~/.local/bin, although it is yours. Allow it with: chmod u+w ~/.local ~/.local/bin  and paste the line again."
fi
tmp=$(mktemp "$bin/.kp-download.XXXXXX")
trap 'rm -f "$tmp"' EXIT
trap 'exit 1' INT TERM HUP

printf 'Getting kingo-pod %s …\n' "$version"
if command -v curl >/dev/null 2>&1; then
	curl -fsSL --retry 2 -o "$tmp" "$from/kp-$os-$arch" ||
		die "the download did not work, and nothing was installed. Check the internet connection, then paste the line again."
elif command -v wget >/dev/null 2>&1; then
	wget -q -O "$tmp" "$from/kp-$os-$arch" ||
		die "the download did not work, and nothing was installed. Check the internet connection, then paste the line again."
else
	die "kingo-pod needs curl or wget to download itself. On Ubuntu: sudo apt install curl"
fi
if command -v sha256sum >/dev/null 2>&1; then
	got=$(sha256sum "$tmp" | cut -d ' ' -f 1)
else
	got=$(shasum -a 256 "$tmp" | cut -d ' ' -f 1)
fi
[ "$got" = "$want" ] ||
	die "the download is not the kingo-pod $version it should be, so nothing was installed. Paste the line again; if you see this again, send this line to your teacher: SHA-256 $got"
chmod 755 "$tmp"
mv -f "$tmp" "$bin/kp"
trap - EXIT
printf '✓ kingo-pod %s is in ~/.local/bin.\n\n' "$version"

# kp setup asks in the terminal, also when this script came through a
# pipe (curl … | sh), whose input is the script itself.
if (exec </dev/tty) 2>/dev/null; then
	exec "$bin/kp" setup ${course:+--course "$course"} </dev/tty
fi
exec "$bin/kp" setup ${course:+--course "$course"}
