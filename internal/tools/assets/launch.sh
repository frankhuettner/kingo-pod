# launch.sh: what look, clickthrough and browser-mcp share; each sources it after it set me (its name) and here (this
# folder). kingo writes the paths of the fixed copies into it before each session (kingo 2.0, internal/tools).
node=__NODE__
browser=__BROWSER__
pw=__PLAYWRIGHT__

stop() { printf '%s: %s\n' "$me" "$*" >&2; exit 1; }

# need_copies: stop with what to do when Node.js, playwright-core or the browser is not there yet
need_copies() {
  local ask="Ask the student to run this in their own terminal:  kp update"
  [ -x "$node" ] || stop "Node.js is not there yet. $ask"
  [ -f "$pw/node_modules/playwright-core/package.json" ] || stop "playwright-core is not there yet. $ask"
  [ -x "$browser" ] || stop "the browser is not there yet. $ask"
}

# dev_port_problem <port>: why the port cannot be the student's dev server, or nothing. A number as kingo writes it,
# without leading zeros (the ports below are compared as text, and Chrome takes 05678 for 5678); never nono's proxy,
# nor a port of the course's apps (KINGO_APP_PORTS): a page could reach that service then.
dev_port_problem() {
  local dev=$1 proxy_port
  case "$dev" in
    ''|0*|*[!0-9]*|??????*) echo "the dev server's port is a number without leading zeros, for example 5173"; return ;;
  esac
  if [ "$dev" -lt 1 ] || [ "$dev" -gt 65535 ]; then echo "$dev is not a port"; return; fi
  case " ${KINGO_APP_PORTS:-} " in
    *" $dev "*) echo "port $dev is a port of the course's apps, which the browser never opens, so that no page can reach them. Use your dev server's port, for example 5173."; return ;;
  esac
  proxy_port=$(printf '%s' "${HTTPS_PROXY:-${https_proxy:-}}" | sed -n 's|.*:\([0-9][0-9]*\)/*$|\1|p')
  if [ "$dev" = "$proxy_port" ]; then echo "port $dev is nono's proxy, not a dev server"; fi
}

# run <script> <arguments>: Node.js with setup.js first, for the script. KINGO_PLAYWRIGHT: the folder of kingo's
# playwright-core, which setup.js gives every require and import of Playwright; NODE_PATH the same for require.resolve
# of a tool that looks there. UNDICI-EHPA: Node.js says at every start that its support for HTTPS_PROXY is new; nono
# sets that variable.
run() {
  export KINGO_BROWSER="$browser" KINGO_PLAYWRIGHT="$pw" NODE_PATH="$pw/node_modules"
  exec "$node" --disable-warning=UNDICI-EHPA --require "$here/setup.js" "$@"
}
