#!/usr/bin/env bash
# PreToolUse hook for the Bash tool. Blocks commands the overnight agent must never run.
# Hooks run even with --dangerously-skip-permissions, so this is the real guardrail.
# Exit 2 = block; the stderr message is shown to Claude so it can adjust.
# Regexes live in variables (bash needs that for characters like ; & | > inside [[ =~ ]]).
set -uo pipefail

input="$(cat)"
cmd="$(printf '%s' "$input" | jq -r '.tool_input.command // empty' 2>/dev/null)"
[[ -z "$cmd" ]] && exit 0
lc="$(printf '%s' "$cmd" | tr '[:upper:]' '[:lower:]')"

block() {
  echo "Blocked by .claude/hooks/guard-bash.sh: $1" >&2
  echo "See AGENTS.md and CLAUDE.md. If this is genuinely needed, record a proposed decision and add it to Needs the maintainer in docs/PLAN.md." >&2
  exit 2
}
match() { local re="$1"; [[ "$lc" =~ $re ]]; }

# A git subcommand at a command boundary (allows "git -C dir" / "git -c k=v" first),
# so words inside commit messages such as "fix push handler" don't trigger.
G='(^|[;&|(`[:space:]])git[[:space:]]+(-c[[:space:]]+[^[:space:]]+[[:space:]]+)*'
SEP='[^|;&]*'

# --- git safety --------------------------------------------------------------
match "${G}push([[:space:]]|$)"                               && block "git push is not allowed (local commits only; the human pushes)."
match '--no-verify'                                           && block "--no-verify bypasses the commit hooks."
match "${G}commit([[:space:]]+-[a-z]+)*[[:space:]]+-[a-z]*n([[:space:]]|$)" && block "git commit -n bypasses the commit hooks."
match "${G}config${SEP}core\\.hookspath"                      && block "changing core.hooksPath is not allowed."
match "${G}(filter-branch|filter-repo)"                       && block "history rewriting is not allowed."
match "${G}rebase([[:space:]]|$)"                             && block "rebase is not allowed overnight; merge with --no-ff instead."
match "${G}remote[[:space:]]+(add|set-url|remove|rm)([[:space:]]|$)" && block "changing git remotes is not allowed."
if match "${G}config${SEP}user\\.(name|email)"; then
  # reading the identity is fine; setting it is not
  match "${G}config[[:space:]]+(--get[[:space:]]+)?user\\.(name|email)[[:space:]]*($|[;&|])" \
    || block "the commit author is the human's git identity; don't change it."
fi
match "${G}reset[[:space:]]+(${SEP}[[:space:]])?--hard"       && block "git reset --hard is destructive; log an incident first and prefer git stash / git checkout -- <files>."
match "${G}clean[[:space:]]+-[a-z]*(fd|df)"                   && block "git clean -fd is destructive; remove specific files instead."

# --- attribution in commit messages --------------------------------------------
if match "${G}commit([[:space:]]|$)"; then
  match 'co-authored-by|generated (with|by) [^|;&]*(claude|ai)|claude\.ai/code|🤖' \
    && block "commit messages must not contain AI attribution (no Co-Authored-By, no 'Generated with Claude Code')."
fi

# --- cloud / deploy / secrets ------------------------------------------------
match '(^|[[:space:];&|(])(gcloud|gsutil|bq|kubectl|terraform|flyctl|vercel|wrangler|neonctl)([[:space:]]|$)' \
  && block "cloud CLIs and deploys are maintainer-only (add the step to Needs the maintainer in docs/PLAN.md)."
match 'npm[[:space:]]+publish'                                && block "publishing packages is not allowed."
match '(\.ssh/|\.aws/|\.config/gcloud|\.netrc|id_rsa|id_ed25519|\.docker/config\.json)' \
  && block "touching credential files is not allowed."

# --- destructive filesystem operations ----------------------------------------
T='(/|~|\$home|/home(/[^[:space:]]*)?|/workspace/?|\.|\./|\*|\./\*|\.git/?|docs/?|internal/?|cmd/?|migrations/?|\.claude/?|\.githooks/?)'
match "(^|[;&|[:space:]])rm[[:space:]]+(-[a-z-]+[[:space:]]+)*${T}([[:space:]]|$)" \
  && block "refusing to delete a root, home, workspace, .git, docs, internal, cmd, migrations, .claude or .githooks directory."
# --- protected files: the decision log and the guardrails themselves ---------------
# The log changes only through scripts/decision.sh; hooks, settings and checkers never change overnight.
P='(docs/decisions\.jsonl|\.claude/hooks|\.claude/settings\.json|\.githooks|scripts/decision\.sh|scripts/check-decisions\.sh|scripts/cover-gate\.sh|\.golangci\.yml)'
W='(>|(^|[;&|[:space:]])(rm|mv|cp|tee|truncate|chmod|chown|ln|install|dd)([[:space:]]|$)|sed[[:space:]]+(-[a-z]*[[:space:]]+)*-i|perl[[:space:]]+-[a-z]*i|git[[:space:]]+(checkout|restore|rm|mv)([[:space:]]|$))'
if match "$P" && match "$W"; then
  block "that file is protected (decision log, hooks, settings, git hooks, decision scripts). Change the log only with scripts/decision.sh; ask the maintainer (Needs the maintainer in docs/PLAN.md) to change guardrails."
fi
if match '(^|[[:space:];&|])sudo([[:space:]]|$)'; then
  match 'sudo[[:space:]]+(/usr/local/bin/)?init-firewall\.sh' || block "sudo is not allowed."
fi
match '(^|[[:space:];&|])(mkfs[a-z0-9.]*|dd|shutdown|reboot|halt|poweroff)([[:space:]]|$)' \
  && block "system-level commands are not allowed."

exit 0
