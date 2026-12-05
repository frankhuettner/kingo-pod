#!/bin/bash
# browser-mcp: Playwright's MCP server, with the browser of look and clickthrough and their locks. The agent starts it
# itself, as a server of its own (stdio), when the student gave the project a browser:  kp projects  →  the project  →
# Give its agents a browser  (or  kp projects browser on). Then the agent opens pages, clicks, types and reads them
# with the tools of the server "browser", one step at a time, instead of writing a script for clickthrough.
#
# It takes no arguments: kingo-pod starts it with its own settings. The server is the one in kingo's playwright-core
# (lib/entry/mcp.js), run by kingo's Node.js with setup.js first, so that everything clickthrough holds holds here too
# (setup.js): https pages and files, no http address and no WebSocket to this laptop (lock 1 in Chrome, lock 2 in every
# context), service workers off, no other way to a browser, kingo's browser only. With the open laptop
# (KINGO_OPEN_LAPTOP=1) the pages of this laptop open, as in clickthrough. The dev server of this project
# (KINGO_DEV_PORT) opens as with clickthrough --dev.
#
# What differs from clickthrough: the server makes every browser it starts reachable for other programs (bind), on a
# Unix socket, which the sandbox refuses. setup.js answers that call itself, and nothing listens (KINGO_BROWSER_MCP).
# Tools of pages (WebMCP) are off: a page would add tools that the agent sees. Each session gets a profile of its own,
# in the agent's temporary folder, which goes when the server ends. Pictures go to look/browser/ of the project.
set -u

stop() { printf 'browser-mcp: %s\n' "$*" >&2; exit 1; }
[ "$#" -eq 0 ] || stop "kingo-pod starts this server for the agent, with its own settings; it takes no arguments."

# kingo writes where they are (internal/tools)
node=__NODE__
browser=__BROWSER__
pw=__PLAYWRIGHT__
here=__HERE__
ask="Ask the student to run this in their own terminal:  kp update"
[ -x "$node" ] || stop "Node.js is not there yet. $ask"
[ -f "$pw/node_modules/playwright-core/lib/entry/mcp.js" ] || stop "playwright-core is not there yet. $ask"
[ -x "$browser" ] || stop "the browser is not there yet. $ask"

# Playwright's server reads settings from PLAYWRIGHT_MCP_* too (a port to listen on, another browser): only kingo's.
for v in $(env | sed -n 's/^\(PLAYWRIGHT_MCP_[A-Za-z0-9_]*\)=.*/\1/p'); do unset "$v"; done

# The dev server of this project, as with clickthrough --dev: kingo opened this one port and checked that no app
# answers there (KINGO_DEV_PORT).
dev=${KINGO_DEV_PORT:-}
case "$dev" in ''|0*|*[!0-9]*|??????*) dev="" ;; esac

# A profile of its own for each session; one that a killed server left behind goes after a day.
tmp=${TMPDIR:-/tmp}
find "$tmp" -maxdepth 1 -type d -name 'kingo-browser.*' -mmin +1440 -exec rm -rf {} + 2>/dev/null
profile=$(mktemp -d "$tmp/kingo-browser.XXXXXX") || stop "it cannot make a profile for the browser in $tmp"

export KINGO_BROWSER="$browser" KINGO_PLAYWRIGHT="$pw" NODE_PATH="$pw/node_modules" KINGO_CLICKTHROUGH_DEV="$dev"
export KINGO_BROWSER_MCP=1 KINGO_BROWSER_PROFILE="$profile"
exec "$node" --disable-warning=UNDICI-EHPA --require "$here/setup.js" "$pw/node_modules/playwright-core/lib/entry/mcp.js" \
  --browser chromium --executable-path "$browser" --headless --no-sandbox --user-data-dir "$profile" \
  --output-dir "$PWD/look/browser" --allow-unrestricted-file-access --no-webmcp --block-service-workers
