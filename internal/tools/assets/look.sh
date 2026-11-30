#!/bin/bash
# look: pictures of an HTML page, for the agent: look page.html (look --help).
# kingo writes this file before each session (kingo 2.0, internal/tools).
set -u
node=__NODE__
browser=__BROWSER__
pw=__PLAYWRIGHT__
here=__HERE__
if [ ! -x "$node" ] || [ ! -x "$browser" ] || [ ! -f "$pw/node_modules/playwright-core/package.json" ]; then
  echo "look: the browser is not there yet. Ask the student to run this in their own terminal:  kingo update" >&2
  exit 1
fi
# UNDICI-EHPA: Node.js says at every start that its support for HTTPS_PROXY is new; nono sets that variable.
export KINGO_BROWSER="$browser" KINGO_PLAYWRIGHT="$pw" NODE_PATH="$pw/node_modules"
exec "$node" --disable-warning=UNDICI-EHPA --require "$here/setup.js" "$here/look.cjs" "$@"
