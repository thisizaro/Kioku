#!/usr/bin/env bash
# Validates docs/decisions.jsonl: every line is valid JSON; decision and incident entries carry
# their required fields with allowed values; ids are unique and sequential per type; every
# supersedes/superseded_by reference resolves; no em dashes and no AI attribution anywhere.
# Run with no arguments, or pass a file to check. Exit 0 = valid.
set -euo pipefail

FILE="${1:-docs/decisions.jsonl}"

if [ ! -f "$FILE" ]; then
	echo "check-decisions: no such file: $FILE" >&2
	exit 1
fi

# Fail fast with jq's own parse error if any line is not valid JSON.
if ! jq -e . "$FILE" >/dev/null; then
	echo "check-decisions: $FILE contains a line that is not valid JSON" >&2
	exit 1
fi

# One JSON object per line (no pretty-printed entries spanning lines).
if [ "$(grep -c . "$FILE")" -ne "$(jq -c . "$FILE" | wc -l)" ]; then
	echo "check-decisions: every entry must be exactly one line" >&2
	exit 1
fi

report=$(jq -rs '
  def required:
    if .type == "decision" then
      ["id","type","date","status","area","title","context","options","decision","rationale","tradeoffs","refs","logged_at"]
    elif .type == "incident" then
      ["id","type","date","status","severity","area","title","what_happened","impact","root_cause","resolution","lessons","refs","logged_at"]
    else [] end;
  def num: (.id // "") | capture("^(DEC|INC)-(?<n>[0-9]{4})$").n | tonumber;

  . as $all
  | ($all | map(.id)) as $ids
  | [
      ( $all[] | select(type != "object") | "a line is not a JSON object" ),
      ( $all[] | select(.type != "decision" and .type != "incident")
        | "\(.id // "?"): unknown type \(.type // "(missing)")" ),
      ( $all[] | . as $e | (required - keys) as $m | select(($m | length) > 0)
        | "\($e.id // "?"): missing field(s) \($m | join(", "))" ),
      ( $all[] | select(.type == "decision" and (.id | test("^DEC-[0-9]{4}$") | not))
        | "\(.id // "?"): decision ids look like DEC-0001" ),
      ( $all[] | select(.type == "incident" and (.id | test("^INC-[0-9]{4}$") | not))
        | "\(.id // "?"): incident ids look like INC-0001" ),
      ( $all[] | select(.type == "decision" and (.status | IN("accepted","superseded","proposed") | not))
        | "\(.id): decision status must be accepted, superseded or proposed" ),
      ( $all[] | select(.type == "incident" and (.status | IN("open","resolved") | not))
        | "\(.id): incident status must be open or resolved" ),
      ( $all[] | select(.type == "incident" and (.severity | IN("low","medium","high") | not))
        | "\(.id): severity must be low, medium or high" ),
      ( $all[] | select(.date != null and (.date | tostring | test("^[0-9]{4}-[0-9]{2}-[0-9]{2}$") | not))
        | "\(.id): date \(.date) is not YYYY-MM-DD" ),
      ( $all[] | select(.logged_at != null and (.logged_at | tostring | test("^[0-9]{4}-[0-9]{2}-[0-9]{2}T[0-9:]{8}Z$") | not))
        | "\(.id): logged_at must be a UTC timestamp like 2026-12-02T01:30:00Z" ),
      ( $all[] | select(.options != null and (.options | type) != "array") | "\(.id): options must be an array" ),
      ( $all[] | select(.refs != null and (.refs | type) != "array") | "\(.id): refs must be an array" ),
      ( $all[] | select(.type == "decision" and (.options | type) == "array" and (.options | length) < 1)
        | "\(.id): a decision lists at least one option" ),
      ( $all[] | select(.title != null and (.title | length) > 160) | "\(.id): title longer than 160 characters" ),
      ( $all[] | select(.type == "incident" and .status == "resolved" and ((.resolution // "") | length) == 0)
        | "\(.id): a resolved incident needs a resolution" ),
      ( $ids | group_by(.) | map(select(length > 1) | .[0]) | .[] | "duplicate id: \(.)" ),
      ( ["DEC","INC"][] as $p
        | [ $all[] | select((.id // "") | startswith($p + "-")) | num ] as $ns
        | select(($ns | length) > 0 and ($ns != [range(1; ($ns | length) + 1)]))
        | "\($p) ids must run 1, 2, 3... in file order without gaps" ),
      ( $all[] | . as $e | ([$e.supersedes, $e.superseded_by] | map(select(. != null)))[]
        | select(. as $r | ($ids | index($r)) | not)
        | "\($e.id): references unknown id \(.)" ),
      ( $all[] | select(.status == "superseded" and .superseded_by == null)
        | "\(.id): status is superseded but superseded_by is not set" ),
      ( $all[] | select(tostring | test("\u2014")) | "\(.id // "?"): contains an em dash (not allowed)" ),
      ( $all[] | select(tostring | test("co-authored-by:[^\"]*<[^>]+@|generated with \\[claude code\\]\\(|claude\\.ai/code/session"; "i"))
        | "\(.id // "?"): contains AI attribution text" )
    ]
  | .[]
' "$FILE")

if [ -n "$report" ]; then
	echo "$report" >&2
	echo "check-decisions: $FILE has problems (see above)" >&2
	exit 1
fi

echo "check-decisions: OK ($(grep -c . "$FILE") entries)"
