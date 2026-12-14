#!/usr/bin/env bash
set -euo pipefail
cd "$(dirname "$0")"
export WAYFINDER_VERSION="${WAYFINDER_VERSION:-0.1.0}"
export WAYFINDER_GO="${WAYFINDER_GO:-go}"
"$WAYFINDER_GO" mod download
mkdir -p web/dist
touch web/dist/.gitkeep
if [[ ! -e .git ]]; then
  # GitHub ZIP archives have no Git metadata. Use an isolated metadata directory.
  meta="$(mktemp -d)"
  trap 'rm -rf -- "$meta"' EXIT
  git init -q "$meta"
  export WAYFINDER_ARCHIVE_GIT="$meta/.git"
  git --git-dir="$WAYFINDER_ARCHIVE_GIT" --work-tree="$PWD" -c user.name=Wayfinder -c user.email=build@localhost commit -q --allow-empty -m "build: archive metadata"
fi
bash packaging/build.sh "$@"
