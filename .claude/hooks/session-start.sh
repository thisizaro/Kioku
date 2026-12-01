#!/usr/bin/env bash
# SessionStart hook: re-orients the agent after startup, resume, /clear or compaction.
# Whatever this prints is added to the agent's context.
set -uo pipefail
cd "${CLAUDE_PROJECT_DIR:-.}" || exit 0

echo "## Kioku orientation (from .claude/hooks/session-start.sh)"
echo "Follow AGENTS.md and CLAUDE.md. Re-read the sources of truth (CLAUDE.md section 1) before acting."
echo
if [[ -f docs/PLAN.md ]]; then
  echo "### docs/PLAN.md (status section)"
  sed -n '1,45p' docs/PLAN.md
  echo
fi
if [[ -f docs/decisions.jsonl ]]; then
  echo "### Last 8 decisions.jsonl entries"
  tail -n 8 docs/decisions.jsonl | jq -r '"\(.id) [\(.status)] \(.title)"' 2>/dev/null || tail -n 8 docs/decisions.jsonl
  open=$(jq -r 'select(.type=="incident" and .status=="open") | .id' docs/decisions.jsonl 2>/dev/null | tr '\n' ' ')
  [[ -n "$open" ]] && echo "Open incidents: $open"
  echo
fi
if git rev-parse --git-dir >/dev/null 2>&1; then
  echo "### Git"
  echo "branch: $(git branch --show-current 2>/dev/null)"
  git log --oneline -8 2>/dev/null
  dirty="$(git status --porcelain 2>/dev/null | head -20)"
  [[ -n "$dirty" ]] && { echo "uncommitted changes:"; echo "$dirty"; }
fi
exit 0
