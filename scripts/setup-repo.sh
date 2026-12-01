#!/usr/bin/env bash
# One-time repository setup. Safe to re-run.
#   scripts/setup-repo.sh                      use your global git identity
#   scripts/setup-repo.sh "Your Name" you@example.com
# - initialises git if needed (default branch main)
# - enables the repository's git hooks (.githooks)
# - sets a repository-local commit identity, so commits made inside the dev container are yours
# - validates docs/decisions.jsonl
# - makes the initial commit on main if the repository has no commits yet
set -euo pipefail
cd "$(dirname "$0")/.."

if [ ! -d .git ]; then
	git init -q -b main
	echo "setup: initialised a git repository (branch main)"
fi

git config core.hooksPath .githooks
chmod +x .githooks/* .claude/hooks/*.sh scripts/*.sh
echo "setup: git hooks enabled (core.hooksPath=.githooks)"

name="${1:-$(git config --get user.name || true)}"
email="${2:-$(git config --get user.email || true)}"
if [ -z "$name" ] || [ -z "$email" ]; then
	echo "setup: no git identity found. Re-run with: scripts/setup-repo.sh \"Your Name\" you@example.com" >&2
	exit 1
fi
git config --local user.name "$name"
git config --local user.email "$email"
echo "setup: commits will be authored by $name <$email> (repository-local config)"

scripts/check-decisions.sh

if ! git rev-parse --verify -q HEAD >/dev/null; then
	git add -A
	git commit -q -m "chore: initialise repository with product, architecture and agent rules" \
		-m "Adds the PRD, architecture, plan and decision log, plus the agent rules, hooks and dev container used to build Kioku." \
		-m "Refs: DEC-0016, DEC-0019, DEC-0020"
	echo "setup: initial commit created on main: $(git log --oneline -1)"
else
	echo "setup: repository already has commits; nothing to commit"
fi
