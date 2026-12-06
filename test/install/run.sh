#!/bin/sh
# The installer as a student runs it, in a fresh home folder, with the
# CI's own build in dist/ (job "install" in kingo2.yml): the line, a new
# terminal, the right-click entries on a Mac, kingo status and doctor, a
# damaged download, the line with a course and its next version, kingo
# update to a newer build, and kingo uninstall.
# kingo setup gets the real nono, Claude Code and OpenCode. Needs Go for
# the newer build.
set -eu
cd "$(dirname "$0")/../.."
root=$PWD
dist=$root/dist
work=$(mktemp -d)
fail() {
	echo "FAIL: $*" >&2
	exit 1
}

# without a release, the line installs nothing (install.sh as before the
# first release; the one in the repo names the last release)
sed 's/^version=.*/version=""/' install.sh >"$work/unreleased.sh"
if HOME="$work/nobody" sh "$work/unreleased.sh" >"$work/out" 2>&1; then fail "install.sh without a release"; fi
grep -q "has no release yet" "$work/out" || fail "$(cat "$work/out")"

scripts/stamp-install.sh "$dist" install.sh "$work/install.sh"

# a mistyped switch is no course's address, and a ~/.local/bin that is not
# the student's (made with sudo) stops the line before any download
if HOME="$work/typo" sh "$work/install.sh" -next </dev/null >"$work/out" 2>&1; then fail "install.sh took -next"; fi
grep -q "it knows the switches --next and --help, not -next" "$work/out" || fail "$(cat "$work/out")"
HOME="$work/typo" sh "$work/install.sh" --help </dev/null >"$work/out" 2>&1 || fail "install.sh --help"
grep -q "takes the next kingo-pod before its release" "$work/out" || fail "$(cat "$work/out")"
mkdir -p "$work/locked/.local/bin" && chmod 555 "$work/locked/.local/bin"
if HOME="$work/locked" sh "$work/install.sh" </dev/null >"$work/out" 2>&1; then fail "install.sh into a folder it cannot write"; fi
chmod 755 "$work/locked/.local/bin"
grep -q "cannot write into ~/.local/bin, although it is yours" "$work/out" || fail "$(cat "$work/out")"
# after a release, the CI's pre-release goes into next: the line takes it
# with --next (step 5, part 5b)
next_flag=
if grep -q "^next=\"$(cat "$dist/VERSION")\"\$" "$work/install.sh"; then next_flag=--next; fi

# a newer kingo for kingo update, built as a release is, as version 99.0.0
next=$work/next
scripts/build.sh "$next" 99.0.0 >/dev/null
scripts/stamp-install.sh "$next" install.sh "$next/install.sh"

export HOME="$work/home"
mkdir -p "$HOME"
unset XDG_CONFIG_HOME XDG_DATA_HOME XDG_STATE_HOME XDG_CACHE_HOME ZDOTDIR
case "$(uname -s)" in
Darwin)
	SHELL=$(command -v zsh)
	rc=$HOME/.zshrc
	login=-l
	;;
*)
	SHELL=$(command -v bash)
	rc=$HOME/.bashrc
	login=
	;;
esac
export SHELL
version=$(cat "$dist/VERSION")

echo "== the line"
KINGO_INSTALL_FROM="file://$dist" sh "$work/install.sh" $next_flag </dev/null | tee "$work/out"
kingo=$HOME/.local/bin/kp
[ "$("$kingo" --version)" = "kingo-pod $version" ] || fail "kp --version: $("$kingo" --version)"
grep -q "✓ kingo-pod is set up" "$work/out" || fail "no setup"
for name in nono claude opencode; do
	ls "$HOME/.local/share/kingo-pod/programs/$name"/*/ >/dev/null || fail "kingo setup did not get $name"
done
project=$HOME/projects/practice
[ -f "$project/AGENTS.md" ] || fail "no project"
git -C "$project" log --format=%s | grep -qx "kingo-pod: new project" || fail "no first commit"
grep -q '^# >>> kingo-pod >>>$' "$rc" || fail "no block in $rc"

echo "== a new terminal"
# shellcheck disable=SC2086 # $login is one word or none
"$SHELL" $login -i -c 'type kpc; kp --version' >"$work/term" 2>&1 || true
cat "$work/term"
grep -q "kpc is a .*function" "$work/term" || fail "kpc in a new terminal"
grep -qx "kingo-pod $version" "$work/term" || fail "kp in a new terminal"

if [ "$(uname -s)" = Darwin ]; then
	echo "== right-click"
	entry="$HOME/Library/Services/kingo-pod - Claude Code.workflow"
	/System/Library/CoreServices/pbs -read_bundle "$entry" 2>&1 | grep -q "kingo-pod: Claude Code" || fail "pbs does not read $entry"
	# as the Finder would; KINGO_DRY_RUN: write the file, open no Terminal
	KINGO_DRY_RUN=1 /usr/bin/automator -i "$project" "$entry"
	command=$(ls "$HOME/.cache/kingo-pod/right-click/"kpc-*.command)
	cat "$command"
	grep -qx "exec '$kingo' kpc '$project'" "$command" || fail "the right-click file"
fi

echo "== kp status and kp doctor"
# GitHub's install.sh would name the last release: this build is the newest
export KINGO_UPDATE_FROM="file://$work/install.sh"
"$kingo" status | tee "$work/status"
grep -q "^  kpc opens  practice, because it is the project you used last$" "$work/status" || fail "status: kpc opens"
grep -q "You have no key for the model yet" "$work/status" || fail "status: the key"
grep -q "^kingo-pod $version, the newest$" "$work/status" || fail "status: the newest"
"$kingo" status --all | tee "$work/all"
grep -q "^Programs     nono .* there · Claude Code .* there · OpenCode .* there$" "$work/all" || fail "status --all: the agents"
# without a key, doctor says what to do and ends with 1
if "$kingo" doctor >"$work/doctor"; then fail "doctor without a key"; fi
cat "$work/doctor"
grep -q "^✓ The sandbox (nono .*) works on this laptop$" "$work/doctor" || fail "doctor: the sandbox"
grep -q '^✗ You have no key for the model yet' "$work/doctor" || fail "doctor: the key"

echo "== a damaged download"
mkdir "$work/bad"
cp "$dist"/kp-* "$work/bad/"
for f in "$work/bad"/kp-*; do printf x >>"$f"; done
if KINGO_INSTALL_FROM="file://$work/bad" sh "$work/install.sh" $next_flag </dev/null >"$work/out" 2>&1; then fail "a damaged kingo was installed"; fi
grep -q "is not the kingo-pod $version it should be" "$work/out" || fail "$(cat "$work/out")"
[ "$("$kingo" --version)" = "kingo-pod $version" ] || fail "the damaged download replaced kp"
if ls "$HOME/.local/bin"/.kp-download.* >/dev/null 2>&1; then fail "a half download stayed"; fi

echo "== the line with a course"
# The teacher's file on a server on this laptop (kingo takes http only
# there), as the line a teacher shares, which kingo course build gives:
# install.sh <address>; then kingo install <address> finds it there already.
courses=$work/courses
mkdir -p "$courses"
"$kingo" course new "$courses/ci-course" >/dev/null
"$kingo" course build "$courses/ci-course" </dev/null >"$work/build"
grep -q "^       kp install https://example.com/ci-course.kp$" "$work/build" || fail "kp course build gave no line: $(cat "$work/build")"
port=8765
python3 -m http.server "$port" --bind 127.0.0.1 --directory "$courses/ci-course" >"$work/http.log" 2>&1 &
server=$!
trap 'kill $server 2>/dev/null || true' EXIT
for _ in 1 2 3 4 5 6 7 8 9 10; do
	if curl -fsS "http://127.0.0.1:$port/ci-course.kp" -o /dev/null 2>/dev/null; then break; fi
	sleep 1
done
address=http://127.0.0.1:$port/ci-course.kp
KINGO_INSTALL_FROM="file://$dist" sh "$work/install.sh" $next_flag "$address" </dev/null | tee "$work/out"
grep -q "^✓ ci-course is a kingo-pod project now (~/ci-course).$" "$work/out" || fail "the line with a course"
grep -q "^The course ci-course carries a signature. Its fingerprint is " "$work/out" || fail "the course's key"
"$kingo" install "$address" </dev/null | tee "$work/out"
grep -q "^✓ Version 1.0.0 of the course ci-course is installed already.$" "$work/out" || fail "kp install <address>"
[ -f "$HOME/ci-course/course-material/welcome.md" ] || fail "no course material"
grep -qF "$address" "$HOME/.config/kingo-pod/courses.toml" || fail "courses.toml: $(cat "$HOME/.config/kingo-pod/courses.toml")"

echo "== a new version, at the next start"
sleep 1 # http.server says when a file changed to the second
sed -i.bak 's/^version = .*/version = "1.1.0"/; s/^changes = .*/changes = "Workbook 2 is new."/' "$courses/ci-course/kingo-pod-course.toml"
echo "# Workbook 2" >"$courses/ci-course/course-material/workbook-2.md"
"$kingo" course build "$courses/ci-course" </dev/null >/dev/null
# kpcl needs no key; the dry run starts no agent
KINGO_DRY_RUN=1 "$kingo" kpcl "$HOME/ci-course" >"$work/kc" 2>&1 || fail "kpcl: $(cat "$work/kc")"
cat "$work/kc"
grep -q "^kingo-pod is downloading version 1.1.0 of the course ci-course …$" "$work/kc" || fail "kpcl did not get 1.1.0"
grep -q "^  What is new: Workbook 2 is new.$" "$work/kc" && grep -q "^✓ kingo-pod installed version 1.1.0 of the course ci-course. You had version 1.0.0.$" "$work/kc" || fail "kpcl: the message"
[ -f "$HOME/ci-course/course-material/workbook-2.md" ] || fail "no workbook 2"

echo "== a changed file"
sleep 1
sed -i.bak 's/^version = .*/version = "1.2.0"/' "$courses/ci-course/kingo-pod-course.toml"
"$kingo" course build "$courses/ci-course" </dev/null >/dev/null
# one bit in the middle, in the signed content (a byte after the end of
# the tar changes nothing that kingo reads)
python3 -c 'import sys; p = sys.argv[1]; b = bytearray(open(p, "rb").read()); b[len(b) // 2] ^= 1; open(p, "wb").write(b)' "$courses/ci-course/ci-course.kp"
KINGO_DRY_RUN=1 "$kingo" kpcl "$HOME/ci-course" >"$work/kc" 2>&1 || fail "kpcl: $(cat "$work/kc")"
cat "$work/kc"
grep -q "^! kingo-pod did not take the new package of the course ci-course: " "$work/kc" || fail "kpcl took a changed file"
grep -q "^version = .1\.1\.0.$" "$HOME/.config/kingo-pod/courses.toml" || fail "courses.toml after the changed file: $(cat "$HOME/.config/kingo-pod/courses.toml")"
kill $server 2>/dev/null || true
trap - EXIT

echo "== kp update"
export KINGO_UPDATE_FROM="file://$next/install.sh"
KINGO_INSTALL_FROM="file://$next" "$kingo" update | tee "$work/update"
[ "$("$kingo" --version)" = "kingo-pod 99.0.0" ] || fail "kp update: $("$kingo" --version)"
grep -q "^✓ kingo-pod is now version 99.0.0. Before, it was version $version.$" "$work/update" || fail "kingo update: the line"
grep -q "^✓ OpenCode " "$work/update" || fail "kingo update: the new kingo did not get its agents"
"$kingo" update | tee "$work/update"
grep -q "^✓ kingo-pod 99.0.0 is the newest.$" "$work/update" || fail "kingo update again"
if ls "$HOME/.local/bin"/kingo-pod-*.download >/dev/null 2>&1; then fail "a half update stayed"; fi

echo "== kp uninstall"
"$kingo" uninstall --yes
[ ! -e "$kingo" ] || fail "kp is still there"
if grep -q kingo "$rc"; then fail "kingo's lines are still in $rc"; fi
[ -f "$project/AGENTS.md" ] || fail "the project went"
if [ "$(uname -s)" = Darwin ] && ls "$HOME/Library/Services"/kingo*.workflow >/dev/null 2>&1; then fail "right-click entries stayed"; fi
echo "OK"
