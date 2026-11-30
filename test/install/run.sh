#!/bin/sh
# The installer as a student runs it, in a fresh home folder, with the
# CI's own build in dist/ (job "install" in kingo2.yml): the line, a new
# terminal, the right-click entries on a Mac, a damaged download, and
# kingo uninstall. kingo setup gets the real nono, Claude Code and OpenCode.
set -eu
cd "$(dirname "$0")/../.."
root=$PWD
dist=$root/dist
work=$(mktemp -d)
fail() {
	echo "FAIL: $*" >&2
	exit 1
}

# without a release, the line installs nothing
if sh install.sh >"$work/out" 2>&1; then fail "install.sh without a release"; fi
grep -q "has no release yet" "$work/out" || fail "$(cat "$work/out")"

scripts/stamp-install.sh "$dist" install.sh "$work/install.sh"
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
KINGO_INSTALL_FROM="file://$dist" sh "$work/install.sh" </dev/null | tee "$work/out"
kingo=$HOME/.local/bin/kingo
[ "$("$kingo" --version)" = "kingo $version" ] || fail "kingo --version: $("$kingo" --version)"
grep -q "✓ kingo is set up" "$work/out" || fail "no setup"
for name in nono claude opencode; do
	ls "$HOME/.local/share/kingo/programs/$name"/*/ >/dev/null || fail "kingo setup did not get $name"
done
project=$HOME/projects/practice
[ -f "$project/AGENTS.md" ] || fail "no project"
git -C "$project" log --format=%s | grep -qx "kingo: new project" || fail "no first commit"
grep -q '^# >>> kingo >>>$' "$rc" || fail "no block in $rc"

echo "== a new terminal"
# shellcheck disable=SC2086 # $login is one word or none
"$SHELL" $login -i -c 'type kc; kingo --version' >"$work/term" 2>&1 || true
cat "$work/term"
grep -q "kc is a .*function" "$work/term" || fail "kc in a new terminal"
grep -qx "kingo $version" "$work/term" || fail "kingo in a new terminal"

if [ "$(uname -s)" = Darwin ]; then
	echo "== right-click"
	entry="$HOME/Library/Services/kingo - Claude Code.workflow"
	/System/Library/CoreServices/pbs -read_bundle "$entry" 2>&1 | grep -q "kingo: Claude Code" || fail "pbs does not read $entry"
	# as the Finder would; KINGO_DRY_RUN: write the file, open no Terminal
	KINGO_DRY_RUN=1 /usr/bin/automator -i "$project" "$entry"
	command=$(ls "$HOME/.cache/kingo/right-click/"kc-*.command)
	cat "$command"
	grep -qx "exec '$kingo' kc '$project'" "$command" || fail "the right-click file"
fi

echo "== a damaged download"
mkdir "$work/bad"
cp "$dist"/kingo-* "$work/bad/"
for f in "$work/bad"/kingo-*; do printf x >>"$f"; done
if KINGO_INSTALL_FROM="file://$work/bad" sh "$work/install.sh" </dev/null >"$work/out" 2>&1; then fail "a damaged kingo was installed"; fi
grep -q "is not the kingo $version it should be" "$work/out" || fail "$(cat "$work/out")"
[ "$("$kingo" --version)" = "kingo $version" ] || fail "the damaged download replaced kingo"
if ls "$HOME/.local/bin"/.kingo-download.* >/dev/null 2>&1; then fail "a half download stayed"; fi

echo "== kingo uninstall"
"$kingo" uninstall --yes
[ ! -e "$kingo" ] || fail "kingo is still there"
if grep -q kingo "$rc"; then fail "kingo's lines are still in $rc"; fi
[ -f "$project/AGENTS.md" ] || fail "the project went"
if [ "$(uname -s)" = Darwin ] && ls "$HOME/Library/Services"/kingo*.workflow >/dev/null 2>&1; then fail "right-click entries stayed"; fi
echo "OK"
