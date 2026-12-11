#!/usr/bin/env bash
# Start an independent acceptance session for a CI-passing candidate.
set -euo pipefail

if ROOT_DIR=$(git rev-parse --show-toplevel 2>/dev/null); then
  :
else
  echo "Error: run this script inside the repository." >&2
  exit 1
fi

cd "${ROOT_DIR}"

CANDIDATE="${1:-}"
if [[ ! "$CANDIDATE" =~ ^[0-9a-f]{40}$ ]]; then
  echo "Usage: $0 <CI-passing 40-character candidate SHA>" >&2
  exit 1
fi

if [[ ! -f AGENTS.md ]]; then
  echo "Error: AGENTS.md not found." >&2
  exit 1
fi

if [[ ! -f docs/goals/current.md ]]; then
  echo "Error: docs/goals/current.md not found." >&2
  exit 1
fi

if ! command -v codex >/dev/null 2>&1; then
  echo "Error: codex command not found. Install Codex CLI and ensure it is in PATH." >&2
  exit 1
fi

GOAL_STATE=$(sed -n 's/^- State:[[:space:]]*//p' docs/goals/current.md | head -n 1)
case "${GOAL_STATE}" in
  ready|in_progress)
    ;;
  idle)
    echo "Error: current goal is idle. Define a concrete goal before starting Codex." >&2
    exit 1
    ;;
  completed)
    echo "Error: current goal is completed. Archive it and define the next goal before starting Codex." >&2
    exit 1
    ;;
  blocked)
    echo "Error: current goal is blocked. Resolve or replace the documented blocker before restarting Codex." >&2
    exit 1
    ;;
  "")
    echo "Error: current goal has no State value." >&2
    exit 1
    ;;
  *)
    echo "Error: unsupported goal state '${GOAL_STATE}'. Expected one of: idle, ready, in_progress, completed, blocked." >&2
    exit 1
    ;;
esac

if [[ -n "$(git status --porcelain)" ]]; then
  echo "Error: working tree is not clean. Commit, push, or preserve existing work before starting a new goal." >&2
  git status --short >&2
  exit 1
fi

CURRENT_BRANCH=$(git branch --show-current)
if [[ "${CURRENT_BRANCH}" != "platform-core" ]]; then
  echo "Error: switch to platform-core before independent acceptance." >&2
  exit 1
fi

if ! git rev-parse --abbrev-ref --symbolic-full-name '@{upstream}' >/dev/null 2>&1; then
  echo "Error: branch '${CURRENT_BRANCH}' has no configured upstream." >&2
  exit 1
fi

echo "==> Synchronizing ${CURRENT_BRANCH} with its upstream"
git pull --ff-only origin platform-core
if [[ "$(git rev-parse HEAD)" != "$CANDIDATE" ]]; then
  echo "Error: candidate does not match synchronized HEAD." >&2
  exit 1
fi
if ! command -v gh >/dev/null 2>&1; then
  echo "Error: gh is required to verify candidate CI status." >&2
  exit 1
fi
CI_STATE=$(gh api "repos/oublie6/awesome-zero-platform/commits/$CANDIDATE/status" --jq '[.statuses[] | select(.context == "ci/full")][0].state // "missing"')
if [[ "$CI_STATE" != "success" ]]; then
  echo "Error: exact candidate ci/full is not successful: $CI_STATE" >&2
  exit 1
fi

PROMPT=$(cat <<EOF
Read AGENTS.md and docs/goals/current.md. Independently accept exact candidate ${CANDIDATE} on platform-core, whose ci/full is successful. This is acceptance, not development. Review the integrated changes and execute the documented acceptance checks, recording exact commands, results, evidence and defects. Do not edit production code, tests, goal status or branch refs. Do not commit or push. Report findings to ChatGPT; stop if the candidate changes.
EOF
)

exec env TERM=screen-256color COLORTERM=truecolor codex "${PROMPT}"
