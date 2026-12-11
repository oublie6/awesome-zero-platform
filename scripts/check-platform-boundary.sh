#!/usr/bin/env bash
# Run from any directory in a platform-core checkout.
set -euo pipefail
cd "$(git rev-parse --show-toplevel)"
if [[ -d server/business || -d clients/fair-doudizhu-cocos ]]; then
  echo "Concrete business or game client found in platform-core" >&2
  exit 1
fi
# Reject concrete business imports and inverted dependencies, including test files.
for dir in server/foundation server/platform server/apps; do
  if grep -R -n --include='*.go' 'github.com/oublie6/awesome-zero-platform/server/business' "$dir"; then
    echo "Concrete business dependency found in $dir" >&2
    exit 1
  fi
done
if grep -R -n --include='*.go' -E 'github.com/oublie6/awesome-zero-platform/server/(platform|apps)/' server/foundation; then
  echo "Foundation dependency direction violated" >&2
  exit 1
fi
if grep -R -n --include='*.go' 'github.com/oublie6/awesome-zero-platform/server/apps/' server/platform; then
  echo "Platform dependency direction violated" >&2
  exit 1
fi
if grep -Ein '^[[:space:]]*CREATE[[:space:]]+TABLE[[:space:]]+(IF[[:space:]]+NOT[[:space:]]+EXISTS[[:space:]]+)?`?(game_|doudizhu_)' server/database/schema/current.sql; then
  echo "Game tables found in platform schema" >&2
  exit 1
fi
echo "Standalone platform boundary passed"
