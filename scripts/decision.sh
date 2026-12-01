#!/usr/bin/env bash
# The only way agents change docs/decisions.jsonl. Validates before writing.
#
#   scripts/decision.sh add <<'JSON'            append a new decision or incident
#   {"type":"decision","area":"srs","title":"...","context":"...","options":["..."],
#    "decision":"...","rationale":"...","tradeoffs":"...","refs":["..."]}
#   JSON
#       id (DEC-/INC-NNNN), logged_at (UTC) and date (today, local) are filled in.
#       status defaults to "accepted" (decision) or "open" (incident).
#       An incident may omit root_cause/resolution/lessons while open (they default to "").
#
#   scripts/decision.sh resolve INC-0003 "<resolution>" ["<lessons>"]
#   scripts/decision.sh supersede DEC-0004 DEC-0010     (old, new)
#   scripts/decision.sh accept DEC-0012                 (proposed -> accepted, maintainer only)
#   scripts/decision.sh show DEC-0004
#   scripts/decision.sh list [open|proposed]
#
# The two in-place edits allowed by the project rules are resolving an incident and marking a
# decision superseded; `accept` exists for the maintainer to confirm a proposed decision.
set -euo pipefail

ROOT="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
FILE="${DECISIONS_FILE:-$ROOT/docs/decisions.jsonl}"
CHECK="$ROOT/scripts/check-decisions.sh"

die() { echo "decision.sh: $*" >&2; exit 1; }
command -v jq >/dev/null || die "jq is required"
[ -f "$FILE" ] || touch "$FILE"

# Write $1 (a full candidate file) over $FILE only if it validates.
commit_file() {
	local candidate="$1"
	if ! "$CHECK" "$candidate" >/dev/null 2>"$candidate.err"; then
		cat "$candidate.err" >&2
		rm -f "$candidate" "$candidate.err"
		die "not written: the result would not pass check-decisions.sh"
	fi
	rm -f "$candidate.err"
	mv "$candidate" "$FILE"
}

next_id() { # $1 = DEC or INC
	local n
	n=$(jq -r --arg p "$1-" 'select(.id|startswith($p)) | .id' "$FILE" | sed 's/.*-//' | sort -n | tail -1)
	printf '%s-%04d' "$1" $(( 10#${n:-0} + 1 ))
}

cmd="${1:-}"; shift || true
case "$cmd" in
add)
	entry="$(cat)"
	[ -n "$entry" ] || die "pass the entry as JSON on stdin"
	echo "$entry" | jq -e 'type == "object"' >/dev/null 2>&1 || die "stdin is not a JSON object"
	type=$(echo "$entry" | jq -r '.type // empty')
	case "$type" in
		decision) prefix=DEC ;;
		incident) prefix=INC ;;
		*) die "type must be \"decision\" or \"incident\"" ;;
	esac
	echo "$entry" | jq -e 'has("id") or has("logged_at")' >/dev/null && die "don't set id or logged_at; they are assigned"
	id=$(next_id "$prefix")
	today=$(date +%F)
	now=$(date -u +%Y-%m-%dT%H:%M:%SZ)
	line=$(echo "$entry" | jq -c --arg id "$id" --arg today "$today" --arg now "$now" '
		{id: $id} + . + {logged_at: $now}
		| .date //= $today
		| if .type == "decision" then .status //= "accepted"
		  else .status //= "open" | .root_cause //= "" | .resolution //= "" | .lessons //= "" end
		| .refs //= []
		| . as $e
		| (["id","type","date","status","severity","area","title","context","options","decision","rationale","tradeoffs",
		    "what_happened","impact","root_cause","resolution","lessons","supersedes","superseded_by","refs","logged_at"]) as $order
		| reduce ($order[] | select(. as $k | $e | has($k))) as $k ({}; . + {($k): $e[$k]})
		| . + ($e | with_entries(select(.key as $k | $order | index($k) | not)))')
	tmp=$(mktemp "$FILE.XXXX")
	cat "$FILE" > "$tmp"
	printf '%s\n' "$line" >> "$tmp"
	commit_file "$tmp"
	echo "$id"
	;;
resolve)
	id="${1:-}"; resolution="${2:-}"; lessons="${3:-}"
	[[ "$id" =~ ^INC-[0-9]{4}$ ]] || die "usage: resolve INC-NNNN \"<resolution>\" [\"<lessons>\"]"
	[ -n "$resolution" ] || die "a resolution is required"
	jq -e --arg id "$id" 'select(.id == $id)' "$FILE" >/dev/null || die "$id not found"
	tmp=$(mktemp "$FILE.XXXX")
	jq -c --arg id "$id" --arg r "$resolution" --arg l "$lessons" '
		if .id == $id then .status = "resolved" | .resolution = $r | (if $l != "" then .lessons = $l else . end) else . end' "$FILE" > "$tmp"
	commit_file "$tmp"
	echo "$id resolved"
	;;
supersede)
	old="${1:-}"; new="${2:-}"
	[[ "$old" =~ ^DEC-[0-9]{4}$ && "$new" =~ ^DEC-[0-9]{4}$ ]] || die "usage: supersede DEC-old DEC-new"
	for i in "$old" "$new"; do jq -e --arg id "$i" 'select(.id == $id)' "$FILE" >/dev/null || die "$i not found"; done
	tmp=$(mktemp "$FILE.XXXX")
	jq -c --arg o "$old" --arg n "$new" '
		if .id == $o then .status = "superseded" | .superseded_by = $n
		elif .id == $n then .supersedes //= $o
		else . end' "$FILE" > "$tmp"
	commit_file "$tmp"
	echo "$old superseded by $new"
	;;
accept)
	id="${1:-}"
	[[ "$id" =~ ^DEC-[0-9]{4}$ ]] || die "usage: accept DEC-NNNN"
	tmp=$(mktemp "$FILE.XXXX")
	jq -c --arg id "$id" 'if .id == $id and .status == "proposed" then .status = "accepted" else . end' "$FILE" > "$tmp"
	commit_file "$tmp"
	echo "$id accepted"
	;;
show)
	jq --arg id "${1:-}" 'select(.id == $id)' "$FILE"
	;;
list)
	case "${1:-}" in
		open)     jq -r 'select(.type=="incident" and .status=="open") | "\(.id)  [\(.severity)] \(.title)"' "$FILE" ;;
		proposed) jq -r 'select(.type=="decision" and .status=="proposed") | "\(.id)  \(.title)"' "$FILE" ;;
		*)        jq -r '"\(.id)  \(.status)  \(.title)"' "$FILE" ;;
	esac
	;;
*)
	sed -n '2,20p' "$0" | sed 's/^# \{0,1\}//'
	exit 1
	;;
esac
