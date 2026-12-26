#!/usr/bin/env bash
# Prints the CodeQL matrix ("include=[…]") for the changes from commit $1 to
# commit $2: JavaScript alone if all code that changed belongs to the website,
# else every language, also when the changes cannot be told (.github/workflows/codeql.yml).
set -euo pipefail

js='{"language":"javascript-typescript","build-mode":"none"}'
all="[{\"language\":\"go\",\"build-mode\":\"autobuild\"},$js,{\"language\":\"actions\",\"build-mode\":\"none\"}]"

include=$all
if [ -n "${1:-}" ] && files=$(git diff --no-renames --name-only "$1...$2" 2>/dev/null); then
  # The texts, as in the workflow's list of paths.
  code=$(grep -vE '\.md$|^docs/|^website/public/|^website/\.gitignore$|^(LICENSE|NOTICE)$' <<<"$files" || true)
  if [ -n "$code" ] && ! grep -qv '^website/' <<<"$code"; then
    include="[$js]"
  fi
fi
echo "include=$include"
