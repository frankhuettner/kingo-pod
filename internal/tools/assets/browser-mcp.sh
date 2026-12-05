#!/bin/bash
# browser-mcp: Playwright's MCP server, with the browser of look and clickthrough and their locks. The agent starts it
# itself, as a server of its own (stdio), when the student gave the project a browser:  kp projects  →  the project  →
# Give its agents a browser  (or  kp projects browser on). Then the agent opens pages, clicks, types and reads them
# with the tools of the server "browser", one step at a time, instead of writing a script for clickthrough.
#
# It takes no arguments: kingo-pod starts it with its own settings. The server is the one in kingo's playwright-core
# (lib/entry/mcp.js), run by kingo's Node.js with setup.js first, so that everything clickthrough holds holds here too
# (setup.js): https pages, no http address and no WebSocket to this laptop (lock 1 in Chrome, lock 2 in every
# context), service workers off, no other way to a browser, kingo's browser only. With the open laptop
# (KINGO_OPEN_LAPTOP=1) the pages of this laptop open, as in clickthrough. The dev server of this project
# (KINGO_DEV_PORT) opens as with clickthrough --dev, after the same checks.
#
# What differs from clickthrough (part 7c; this is the one place that says why):
# - bind. The server makes every browser it starts reachable for other programs (browser.bind() in
#   tools/mcp/browserFactory.ts), on a Unix socket, which the sandbox refuses (tried on 14 Nov 2026), and no switch
#   turns it off. setup.js answers that call itself in the server's own process, and nothing listens
#   (KINGO_BROWSER_MCP). The server uses the answer only for a browser shared between clients (--isolated,
#   --shared-browser-context), which would need connect(), and that stays closed.
# - Files. The agent's tools run without asking, so the server reaches no file of the project: its workspace is the
#   project's look/browser/ (--ignore-roots, and it starts there), where its pictures, PDFs and other files go and
#   from where it reads one to upload; and it opens no file:// address (Playwright refuses those without
#   --allow-unrestricted-file-access). For a file of the project: look, clickthrough, or the dev server.
# - Tools of pages (WebMCP) are off: a page would add tools that the agent sees.
# - Each session gets a profile of its own in the agent's temporary folder, which the server's process deletes when it
#   ends (KINGO_BROWSER_PROFILE); one that a killed server left behind goes after a day.
set -u
me=browser-mcp
here=__HERE__
. "$here/launch.sh"
[ "$#" -eq 0 ] || stop "kingo-pod starts this server for the agent, with its own settings; it takes no arguments."
need_copies
mcp="$pw/node_modules/playwright-core/lib/entry/mcp.js"
[ -f "$mcp" ] || stop "kingo's playwright-core has no MCP server. Ask the student to run this in their own terminal:  kp update"

# Playwright's server reads settings from PLAYWRIGHT_MCP_* too (a port to listen on, another browser): only kingo's.
for v in $(env | sed -n 's/^\(PLAYWRIGHT_MCP_[A-Za-z0-9_]*\)=.*/\1/p'); do unset "$v"; done

dev=${KINGO_DEV_PORT:-}
if [ -n "$dev" ]; then
  why=$(dev_port_problem "$dev")
  if [ -n "$why" ]; then
    printf 'browser-mcp: KINGO_DEV_PORT=%s: %s. The browser opens no dev server.\n' "$dev" "$why" >&2
    dev=""
  fi
fi

tmp=${TMPDIR:-/tmp}
find "$tmp" -maxdepth 1 -type d -name 'kingo-browser.*' -mmin +1440 -exec rm -rf {} + 2>/dev/null
profile=$(mktemp -d "$tmp/kingo-browser.XXXXXX") || stop "it cannot make a profile for the browser in $tmp"
out="$PWD/look/browser"
mkdir -p "$out" && cd "$out" || stop "it cannot make its folder $out"

export KINGO_CLICKTHROUGH_DEV="$dev" KINGO_BROWSER_MCP=1 KINGO_BROWSER_PROFILE="$profile"
run "$mcp" --browser chromium --executable-path "$browser" --headless --no-sandbox --user-data-dir "$profile" \
  --output-dir "$out" --ignore-roots --no-webmcp --block-service-workers
