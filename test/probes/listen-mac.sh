#!/bin/bash
# Probe D (step 4c2, Frank 2 Dec 2026: "D"): can a Seatbelt rule keep a
# program in kingo's open sandbox (kcy) from listening on every network
# card, and let it listen on this laptop only? nono says Seatbelt "cannot
# filter bind/inbound by port" (sandbox/macos.rs) and allows network-bind
# and network-inbound for all; this tries rules by address on top. Not a
# test: it prints what it finds ("R D …").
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
(
	umask 077
	mkdir -p "$HOME/.config/kingo"
	[ -f "$HOME/.config/kingo/keys.toml" ] ||
		printf '[[key]]\nname = "course key"\nkind = "openrouter"\nvalue = "sk-or-v1-%064d"\nadded = 2026-12-01T00:00:00Z\n' 0 >"$HOME/.config/kingo/keys.toml"
)
cp test/probes/bind.py "$P/bind.py"
card=$(ipconfig getifaddr en0 2>/dev/null || ipconfig getifaddr en1 2>/dev/null)
r "D card address: ${card:-none}"

out=$(cd "$P" && KINGO_DRY_RUN=1 "$K" kcy "$P" </dev/null 2>&1)
read -ra words <<<"$(printf '%s\n' "$out" | grep -m1 '/programs/nono/')"
pre=()
for w in "${words[@]}"; do
	case $w in */programs/claude/*) break ;; esac
	pre+=("$w")
done
profile=$(printf '%s\n' "$out" | sed -n 's/^ *profile: //p' | head -1)
[ -f "$profile" ] || {
	r "D no profile: $(head -c 300 <<<"$out")"
	exit 0
}

# connect from outside the sandbox: to the card's address and to 127.0.0.1
knock() {
	python3 - "$1" "$2" <<'PY'
import socket, sys
for host, port in ((sys.argv[1], int(sys.argv[2])), ("127.0.0.1", int(sys.argv[2])), ("127.0.0.1", int(sys.argv[2]) + 1)):
    try:
        socket.create_connection((host, port), timeout=2).close(); print(f"{host}:{port} connect ok")
    except OSError as e:
        print(f"{host}:{port} connect {e.strerror or e}")
PY
}

n=0
while IFS= read -r rules; do
	n=$((n + 1))
	variant="$tmp/variant-$n.json"
	python3 - "$profile" "$variant" "$rules" <<'PY'
import json, sys
p = json.load(open(sys.argv[1]))
p["unsafe_macos_seatbelt_rules"] = p.get("unsafe_macos_seatbelt_rules", []) + json.loads(sys.argv[3])
json.dump(p, open(sys.argv[2], "w"), indent=2)
PY
	args=()
	for w in "${pre[@]}"; do
		[ "$w" = "$profile" ] && w=$variant
		args+=("$w")
	done
	port=$((20000 + n * 10))
	(cd "$P" && "${args[@]}" python3 bind.py "$port" 6 >"$tmp/bind-$n.out" 2>&1) &
	bp=$!
	sleep 2
	k=$(knock "${card:-127.0.0.1}" "$port" | tr '\n' ' ')
	wait $bp
	r "D variant $n $rules: inside: $(tr '\n' ' ' <"$tmp/bind-$n.out" | head -c 400) · outside: $k"
done <<'RULES'
[]
["(deny network-bind (local ip \"*:*\"))", "(allow network-bind (local ip \"localhost:*\"))"]
["(deny network-bind (local ip \"*:*\"))"]
["(deny network-bind (local tcp \"*:*\"))", "(allow network-bind (local tcp \"localhost:*\"))"]
["(deny network-inbound (local ip \"*:*\"))", "(allow network-inbound (local ip \"localhost:*\"))"]
["(deny network-inbound (remote ip \"*:*\"))", "(allow network-inbound (remote ip \"localhost:*\"))"]
RULES
r "D the profile's network rules for kcy: $(python3 -c 'import json,sys; p=json.load(open(sys.argv[1])); print(json.dumps(p.get("platform_overrides",{}).get("macos")), p.get("unsafe_macos_seatbelt_rules"))' "$profile" | head -c 400)"
exit 0
