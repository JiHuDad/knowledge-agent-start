#!/usr/bin/env bash
set -euo pipefail

# Manage parallel track worktrees and print ready-to-paste AI agent starter prompts.
# Compatible with macOS default Bash 3.2+ and Linux Bash.

ROOT="$(git rev-parse --show-toplevel 2>/dev/null || pwd)"
WT_DIR="$ROOT/.worktrees"
ALL_TRACKS="t1 t2 t3 t4 t5 t6"

track_doc() {
  case "$1" in
    t1) echo "docs/tracks/t1-core.md" ;;
    t2) echo "docs/tracks/t2-acquisition.md" ;;
    t3) echo "docs/tracks/t3-knowledge-wiki.md" ;;
    t4) echo "docs/tracks/t4-retrieval-sot.md" ;;
    t5) echo "docs/tracks/t5-web-ops.md" ;;
    t6) echo "docs/tracks/t6-skills-eval.md" ;;
    *) return 1 ;;
  esac
}

usage() {
  cat <<'EOF'
Usage: scripts/tracks.sh <command> [args]

Commands:
  up [t1..t6]      Create git worktrees under .worktrees/<track> on branch feat/<track>
  status           Show active worktrees and short git status
  prompt <t1..t6>  Print the AI agent starter prompt for the given track
  down [t1..t6]    Remove track worktrees (branches are kept)
EOF
}

ensure_initial_commit() {
  if ! git -C "$ROOT" rev-parse --verify HEAD >/dev/null 2>&1; then
    echo "error: repository has no commits yet. Make an initial commit on main first:" >&2
    echo "  git add . && git commit -m 'chore: initialize team starter repository'" >&2
    exit 1
  fi
}

cmd_up() {
  ensure_initial_commit
  mkdir -p "$WT_DIR"
  local targets="${*:-$ALL_TRACKS}"
  for t in $targets; do
    if ! track_doc "$t" >/dev/null; then
      echo "error: unknown track '$t' (expected one of: $ALL_TRACKS)" >&2
      exit 1
    fi
    local branch="feat/$t"
    local path="$WT_DIR/$t"
    if [ -d "$path" ]; then
      echo "[skip] $path already exists"
      continue
    fi
    if git -C "$ROOT" show-ref --verify --quiet "refs/heads/$branch"; then
      git -C "$ROOT" worktree add "$path" "$branch"
    else
      git -C "$ROOT" worktree add -b "$branch" "$path" HEAD
    fi
    echo "[ok]   $path -> $branch"
  done
}

cmd_status() {
  git -C "$ROOT" worktree list
  echo ""
  for t in $ALL_TRACKS; do
    local path="$WT_DIR/$t"
    if [ -d "$path" ]; then
      local branch dirty
      branch="$(git -C "$path" rev-parse --abbrev-ref HEAD 2>/dev/null || echo "?")"
      dirty="$(git -C "$path" status --porcelain | wc -l | tr -d ' ')"
      printf "  %-4s %-16s (%s changed files)  %s\n" "$t" "$branch" "$dirty" "$path"
    fi
  done
}

cmd_prompt() {
  local t="${1:-}"
  if [ -z "$t" ] || ! doc="$(track_doc "$t")"; then
    echo "usage: scripts/tracks.sh prompt <t1|t2|t3|t4|t5|t6>" >&2
    exit 1
  fi
  local full="$ROOT/$doc"
  if [ ! -f "$full" ]; then
    echo "error: track brief not found: $full" >&2
    exit 1
  fi
  # Extract the fenced ```text ... ``` block from the track brief.
  awk '
    /^```text$/ { in_block=1; next }
    /^```$/ && in_block { exit }
    in_block { print }
  ' "$full"
}

cmd_down() {
  local targets="${*:-$ALL_TRACKS}"
  for t in $targets; do
    local path="$WT_DIR/$t"
    if [ -d "$path" ]; then
      git -C "$ROOT" worktree remove "$path"
      echo "[removed] $path"
    fi
  done
}

case "${1:-}" in
  up)     shift; cmd_up "$@" ;;
  status) cmd_status ;;
  prompt) shift; cmd_prompt "${1:-}" ;;
  down)   shift; cmd_down "$@" ;;
  *)      usage; exit 1 ;;
esac
