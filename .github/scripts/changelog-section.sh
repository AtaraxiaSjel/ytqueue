#!/usr/bin/env bash
set -euo pipefail

usage() {
  echo "usage: $0 <Server|Extension> <version>" >&2
  exit 2
}

[[ $# -eq 2 ]] || usage
component="$1"
version="$2"

notes="$(
  awk -v component="$component" -v version="$version" '
    $0 == "## " component { in_component = 1; next }
    /^## / { in_component = 0 }
    in_component && index($0, "### [" version "]") == 1 { in_version = 1; next }
    in_component && in_version && /^### \[/ { exit }
    in_component && in_version { print }
  ' CHANGELOG.md
)"

if [[ -z "${notes//[[:space:]]/}" ]]; then
  echo "error: no changelog section for $component $version" >&2
  exit 1
fi

printf '%s\n' "$notes"
