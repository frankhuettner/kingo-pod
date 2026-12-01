#!/bin/bash
# Probe 5 of step 4 (plan, part 4-0): can a program in kingo's sandbox reach
# a Unix socket where Podman or Docker keep theirs, or use Podman? Once with
# kc's profile (the key's route) and once with kcl's (login, network open).
# Not a test: it prints what it finds ("R 5 …").
set -u
cd "$(dirname "$0")/../.."
r() {
	printf 'R %s\n' "$*"
	printf -- '- %s\n' "$*" >>"${GITHUB_STEP_SUMMARY:-/dev/null}"
}
tmp=${RUNNER_TEMP:-$(mktemp -d)}
K="$tmp/kingo"
go build -o "$K" ./cmd/kingo || exit 1
"$K" setup --yes </dev/null >"$tmp/setup.log" 2>&1 || {
	tail -40 "$tmp/setup.log"
	exit 1
}
P="$HOME/projects/practice"
[ -d "$P" ] || {
	echo "no practice project"
	tail -40 "$tmp/setup.log"
	exit 1
}
# a made-up key: kc's dry run needs one, and checks none
(
	umask 077
	mkdir -p "$HOME/.config/kingo"
	[ -f "$HOME/.config/kingo/keys.toml" ] ||
		printf '[[key]]\nname = "course key"\nkind = "openrouter"\nvalue = "sk-or-v1-%064d"\nadded = 2026-12-01T00:00:00Z\n' 0 >"$HOME/.config/kingo/keys.toml"
)
cp test/probes/connect.py "$P/connect.py"

os=$(uname -s)
case $os in
Darwin) socks=("$HOME/.docker/run/docker.sock" "${TMPDIR%/}/podman/podman-machine-default-api.sock"
	"$HOME/.local/share/containers/podman/machine/podman.sock" /tmp/kingo-probe.sock) ;;
*) socks=("${XDG_RUNTIME_DIR:-/run/user/$(id -u)}/podman/podman.sock" /tmp/kingo-probe.sock) ;;
esac
python3 test/probes/listen.py "$tmp/listen.ready" "${socks[@]}" &
lp=$!
for _ in $(seq 1 20); do
	[ -f "$tmp/listen.ready" ] && break
	sleep 0.5
done
r "5 $os without a sandbox: $(cd "$P" && python3 connect.py "${socks[@]}" | tr '\n' ' ')"

for mode in kc kcl; do
	out=$(cd "$P" && KINGO_DRY_RUN=1 "$K" $mode "$P" </dev/null 2>&1)
	# the nono line, up to the agent's program (under Linux a note on the
	# browser's packages can come first)
	read -ra words <<<"$(printf '%s\n' "$out" | grep -m1 '/programs/nono/')"
	pre=()
	for w in "${words[@]}"; do
		case $w in */programs/claude/* | */programs/opencode/*) break ;; esac
		pre+=("$w")
	done
	[ ${#pre[@]} -gt 3 ] || {
		r "5 $os $mode: no nono line: $(head -c 300 <<<"$out")"
		continue
	}
	r "5 $os $mode runs: ${pre[*]} …"
	r "5 $os $mode: $(cd "$P" && "${pre[@]}" python3 connect.py "${socks[@]}" 2>&1 | tr '\n' ' ')"
	if command -v podman >/dev/null; then
		r "5 $os $mode podman ps: $(cd "$P" && "${pre[@]}" podman ps 2>&1 | tail -2 | tr '\n' ' ' | head -c 300)"
		r "5 $os $mode podman run with the home: $(cd "$P" && "${pre[@]}" podman run --rm -v "$HOME:/h:ro" docker.io/library/alpine:3 ls /h 2>&1 | tail -2 | tr '\n' ' ' | head -c 300)"
	fi
done
kill $lp 2>/dev/null
exit 0
