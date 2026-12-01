#!/usr/bin/env bash
# Enforces the coverage gates in docs/ARCHITECTURE.md section 16.1 from a Go coverage profile.
#   scripts/cover-gate.sh coverage.out
# Gated packages must reach PKG_MIN statement coverage each; the whole profile must reach TOTAL_MIN.
set -euo pipefail
profile="${1:-coverage.out}"
module="$(go list -m 2>/dev/null || echo github.com/thisizaro/kioku)"
PKG_MIN=85      # fixed on purpose: never lower (AGENTS.md, quality-gates skill)
TOTAL_MIN=75
GATED="${GATED:-internal/domain internal/srs internal/japanese internal/app}"

[ -f "$profile" ] || { echo "cover-gate: no profile at $profile (run make cover)" >&2; exit 1; }

# A profile line: <module>/<pkg>/<file>.go:<start>,<end> <statements> <count>
# Blocks can repeat across test binaries with -coverpkg; merge by block, keeping the max count.
awk -v module="$module/" -v gated="$GATED" -v pmin="$PKG_MIN" -v tmin="$TOTAL_MIN" '
  NR == 1 && /^mode:/ { next }
  {
    block = $1; stmts = $2; count = $3
    if (!(block in seen)) { seen[block] = stmts; hit[block] = 0 }
    if (count > 0) hit[block] = 1
  }
  END {
    n = split(gated, g, " ")
    for (b in seen) {
      file = b; sub(/:.*/, "", file); sub(module, "", file)
      pkg = file; sub(/\/[^\/]+$/, "", pkg)
      tot += seen[b]; cov += hit[b] * seen[b]
      ptot[pkg] += seen[b]; pcov[pkg] += hit[b] * seen[b]
    }
    fail = 0
    for (i = 1; i <= n; i++) {
      p = g[i]
      if (!(p in ptot) || ptot[p] == 0) { printf "cover-gate: %-22s no statements in profile (package missing or untested)\n", p; fail = 1; continue }
      pct = 100 * pcov[p] / ptot[p]
      status = (pct + 1e-9 >= pmin) ? "ok" : "FAIL"
      if (status == "FAIL") fail = 1
      printf "cover-gate: %-22s %6.1f%%  (min %d%%)  %s\n", p, pct, pmin, status
    }
    tpct = (tot > 0) ? 100 * cov / tot : 0
    tstatus = (tpct + 1e-9 >= tmin) ? "ok" : "FAIL"
    if (tstatus == "FAIL") fail = 1
    printf "cover-gate: %-22s %6.1f%%  (min %d%%)  %s\n", "total", tpct, tmin, tstatus
    exit fail
  }' "$profile"
