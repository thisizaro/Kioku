#!/usr/bin/env bash
# Runs once after the dev container is created (as the vscode user).
set -euo pipefail
cd /workspace

echo "post-create: installing Go tools"
go install github.com/golangci/golangci-lint/v2/cmd/golangci-lint@v2.15.0
go install golang.org/x/vuln/cmd/govulncheck@latest
go install golang.org/x/tools/gopls@latest          # for the gopls-lsp Claude Code plugin

echo "post-create: git hooks"
git config --global --add safe.directory /workspace
git config core.hooksPath .githooks

echo "post-create: checks"
go version
jq --version
scripts/check-decisions.sh
pg_isready -h db -U kioku -d kioku

cat <<'MSG'

Kioku dev container is ready.
Next: run `claude`, sign in, install the plugins (SETUP-OVERNIGHT.md step 5), then start the run.
MSG
