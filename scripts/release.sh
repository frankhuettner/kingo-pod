#!/bin/sh
# Prepares a release of kingo 2, only on Frank's word. The version is the
# one in VERSION.
#
# It builds the four programs and writes their version and SHA-256 into
# install.sh. Then: commit, tag v<version>, and push the tag only. The
# workflow "kingo 2.0 release" builds again from the tag, checks that the
# programs are the ones install.sh names, and publishes them. Push the
# branch after the release is there: the curl line reads install.sh from
# the branch, and before that it would name files that do not exist yet.
set -eu
cd "$(dirname "$0")/.."
scripts/build.sh >/dev/null
scripts/stamp-install.sh dist install.sh install.sh
v=$(cat VERSION)
git --no-pager diff --stat install.sh
echo "Next: git commit -am 'kingo-pod $v' && git tag -a v$v -m 'kingo-pod $v' && git push origin v$v"
echo "When the release v$v is there: git push origin HEAD"
