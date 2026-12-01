#!/usr/bin/env bash
# PreToolUse hook for Edit, Write, MultiEdit and NotebookEdit. Blocks direct edits to the decision
# log and to the guardrails (hooks, settings, git hooks, decision scripts). Exit 2 = block.
set -uo pipefail
input="$(cat)"
path="$(printf '%s' "$input" | jq -r '.tool_input.file_path // .tool_input.notebook_path // empty' 2>/dev/null)"
[[ -z "$path" ]] && exit 0
re='(^|/)(docs/decisions\.jsonl|\.claude/hooks/[^/]+|\.claude/settings\.json|\.githooks/[^/]+|scripts/decision\.sh|scripts/check-decisions\.sh|scripts/cover-gate\.sh|\.golangci\.yml)$'
if [[ "$path" =~ $re ]]; then
  echo "Blocked by .claude/hooks/guard-files.sh: $path is protected." >&2
  echo "Change docs/decisions.jsonl only with scripts/decision.sh (add, resolve, supersede)." >&2
  echo "Guardrail files change only by the maintainer: add the request to Needs the maintainer in docs/PLAN.md." >&2
  exit 2
fi
# No em dashes in anything written to the repo (maintainer rule).
content="$(printf '%s' "$input" | jq -r '[.tool_input.content, .tool_input.new_string, (.tool_input.edits // [] | .[].new_string)] | map(select(. != null)) | join("\n")' 2>/dev/null)"
EMDASH=$'\xe2\x80\x94'   # U+2014, written as bytes so this file has none
if printf '%s' "$content" | grep -qF "$EMDASH"; then
  echo "Blocked by .claude/hooks/guard-files.sh: the text contains an em dash (U+2014). The maintainer's rule is no em dashes anywhere; use a comma, colon, parentheses or a new sentence." >&2
  exit 2
fi
exit 0
