#!/usr/bin/env bash
# Coding agent hook: lint the documentation pages an agent just wrote with Vale,
# and return the alerts to the agent so it can fix them.
#
#   scripts/vale-hook.sh --agent claude   Claude Code PostToolUse (Write|Edit|MultiEdit)
#   scripts/vale-hook.sh --agent codex    Codex PostToolUse (apply_patch)
#   scripts/vale-hook.sh --agent gemini   Gemini CLI AfterTool (write_file|replace)
#
# Reads the hook payload as JSON on stdin. Pages outside website/docs/, and the
# generated website/docs/reference/, are ignored. Errors block: the agent must
# fix them. Warnings are advisory context. stdout carries only the JSON reply,
# because Gemini CLI parses it.
set -u

agent=claude
[ "${1:-}" = --agent ] && agent=${2:-claude}

root=$(cd "$(dirname "$0")/.." && pwd)
payload=$(cat)
cwd=$(printf '%s' "$payload" | jq -r '.cwd // empty' 2>/dev/null)
cwd=${cwd:-$root}

# Claude Code and Gemini CLI name the file. Codex sends an apply_patch body,
# whose `*** Add File:`, `*** Update File:` and `*** Move to:` lines name the files.
paths=$(printf '%s' "$payload" | jq -r '
  ([.tool_response.filePath?, .tool_input.file_path?] | map(strings) | .[]),
  (.tool_input.command? // .tool_input.input? // empty
    | if type == "array" then join("\n") else . end | strings
    | split("\n")[] | capture("^\\*\\*\\* (?:Add File|Update File|Move to): (?<p>.+)$")? | .p)
' 2>/dev/null | sort -u)

files=()
while IFS= read -r path; do
  [ -n "$path" ] || continue
  case "$path" in /*) ;; *) path=$cwd/$path ;; esac
  case "$path" in
    "$root"/website/docs/reference/*) continue ;; # Generated from api/openapi.yaml.
    "$root"/website/docs/*.md | "$root"/website/docs/*.mdx) ;;
    *) continue ;;
  esac
  [ -f "$path" ] || continue
  case " ${files[*]-} " in *" ${path#"$root"/} "*) continue ;; esac
  files+=("${path#"$root"/}")
done <<< "$paths"
[ ${#files[@]} -gt 0 ] || exit 0

cd "$root" || exit 0
# The Makefile pins the Vale version; VALE overrides the command, as in `make docs-lint`.
version=$(sed -n 's/^VALE_VERSION ?= //p' Makefile)
vale=${VALE:-go run github.com/vale-cli/vale/v3/cmd/vale@$version}
if [ ! -d .vale/styles/Google ]; then
  $vale sync >/dev/null 2>&1 || exit 0
fi

# Line output is one `path:line:column:rule:message` per alert and no summary, so
# any output from a passing run is a warning. `go run` adds an "exit status" line.
output=$($vale --output=line --minAlertLevel=warning "${files[@]}" 2>&1)
status=$?
output=$(printf '%s\n' "$output" | grep -v '^exit status ')
# Exit 1 means alerts at error level; anything else means Vale itself failed.
case $status in
  0) [ -n "$output" ] || exit 0 ;;
  1) ;;
  *) printf 'Vale could not run: %s\n' "$output" >&2; exit 0 ;;
esac

if [ "$status" -eq 1 ]; then
  message="The edit was saved, but Vale found errors in ${files[*]}. Fix them, following website/STYLE_GUIDE.md:
$output"
  case $agent in
    # Claude Code shows stderr to the model after a PostToolUse exit 2.
    claude) printf '%s\n' "$message" >&2; exit 2 ;;
    # Codex and Gemini CLI send `reason` to the model in place of the tool result.
    codex) jq -n --arg reason "$message" '{decision: "block", reason: $reason}' ;;
    gemini) jq -n --arg reason "$message" '{decision: "deny", reason: $reason}' ;;
  esac
  exit 0
fi

event=PostToolUse
[ "$agent" = gemini ] && event=AfterTool
jq -n --arg event "$event" --arg text "Vale warnings in ${files[*]} (advisory; keep the wording when it is accurate):
$output" '{hookSpecificOutput: {hookEventName: $event, additionalContext: $text}}'
exit 0
