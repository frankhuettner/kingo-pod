#!/bin/bash
# look: pictures of an HTML page, for the agent: look page.html (look --help).
# kingo writes this file before each session (kingo 2.0, internal/tools).
set -u
me=look
here=__HERE__
. "$here/launch.sh"
need_copies
run "$here/look.cjs" "$@"
