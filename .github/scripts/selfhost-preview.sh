#!/usr/bin/env bash
set -euo pipefail

apply_preview() (
  local pin=$1 first second extra previous status=0 record file entry scratch stage next
  [[ $pin =~ ^[0-9a-f]{40}$ ]] || return 1
  if ! git cat-file -e "$pin^{commit}" 2>/dev/null; then
    git fetch --no-tags --no-write-fetch-head origin "$pin" || return 1
  fi
  read -r first second extra <<< "$(git show -s --format=%P "$pin")"
  [[ -n $second && -z $extra ]] || return 1
  git merge-base --is-ancestor "$first" "$base" || return 1
  git merge-base --is-ancestor "$second" "$target" || return 1
  previous=$(git merge-tree --write-tree --no-messages "$first" "$second") || status=$?
  [[ $status == 1 && $previous == *$'\n'* && ${previous#*$'\n'} == "$stages" ]] || return 1

  scratch=$(mktemp -d) || return 2
  trap 'rm -rf "$scratch"' EXIT
  export GIT_INDEX_FILE="$scratch/index"
  git read-tree "$tree" || return 2
  while IFS=$'\t' read -r record file; do
    [[ $file =~ ^(src|management)/[a-zA-Z0-9_./-]+$ ]] || return 1
    for stage in 1 2 3; do
      [[ $record =~ ^100644\ [0-9a-f]{40}\ $stage$ ]] || return 1
      if [[ $stage != 3 ]]; then
        IFS=$'\t' read -r record next || return 1
        [[ $next == "$file" ]] || return 1
      fi
    done
    entry=$(git ls-tree "$pin" -- "$file") || return 2
    [[ $entry =~ ^100644\ blob\ ([0-9a-f]{40})[[:space:]] ]] || return 1
    git update-index --cacheinfo "100644,${BASH_REMATCH[1]},$file" || return 2
    git diff --cached --check "$base" -- "$file" >&2 || return 1
  done <<< "$stages"
  echo "Reused matching conflict resolutions from $pin" >&2
  git write-tree || return 2
)

# A stable release can predate changes on main, so each may need its own
# reviewed resolution. The first one matching the exact conflict is used.
resolve_preview() {
  local pins pin status
  pins=$(git show "$base:.github/upstream-preview" 2>/dev/null) || return 1
  while IFS= read -r pin <&3; do
    status=0
    apply_preview "$pin" || status=$?
    [[ $status == 1 ]] || return "$status"
  done 3<<< "$pins"
  return 1
}

merge_candidate() {
  local base=$1 target=$2 status=0 result tree stages
  result=$(git merge-tree --write-tree --no-messages "$base" "$target") || status=$?
  tree=${result%%$'\n'*}
  [[ $tree =~ ^[0-9a-f]{40}$ ]] || return 2
  case "$status" in
    0) echo "$tree" ;;
    1)
      [[ $result == *$'\n'* ]] || return 1
      stages=${result#*$'\n'}
      printf '%s\n' "$stages" | cut -f2- | sort -u >&2
      resolve_preview
      ;;
    *) return 2 ;;
  esac
}

check_main() {
  local tag base main stable counts fork_only main_only outstanding status=0 log
  tag=$(gh api "repos/$UPSTREAM_REPOSITORY/releases/latest" --jq .tag_name)
  [[ $tag =~ ^v[0-9]+\.[0-9]+\.[0-9]+$ ]]
  git fetch --no-tags "https://github.com/$UPSTREAM_REPOSITORY.git" \
    "refs/heads/main:refs/preview/main" "refs/tags/$tag:refs/preview/stable"
  base=$(git rev-parse HEAD)
  main=$(git rev-parse refs/preview/main)
  stable=$(git rev-parse 'refs/preview/stable^{commit}')
  counts=$(git rev-list --left-right --count "$base...$main")
  read -r fork_only main_only <<< "$counts"
  outstanding=$(git rev-list --count "$base..$stable")
  log=$(mktemp)
  merge_candidate "$base" "$main" > /dev/null 2>"$log" || status=$?
  {
    printf '## %s main preview\n\n' "$UPSTREAM_REPOSITORY"
    printf 'NetStar `%s` · main `%s` · %s `%s`\n\n' "$base" "$main" "$tag" "$stable"
    printf 'NetStar-only commits %s · main-only commits %s · missing stable commits %s\n\n' \
      "$fork_only" "$main_only" "$outstanding"
    case "$status" in
      0) echo "Merge simulation passed. No changes were published." ;;
      1) echo "Unresolved conflicts. Prepare a separate preview branch." ;;
      *) echo "Merge simulation could not complete." ;;
    esac
    printf '\n'
    sed 's/^/    /' "$log"
  } | tee -a "$GITHUB_STEP_SUMMARY"
  rm -f "$log"
  return "$status"
}

case "${1:-}" in
  tree) merge_candidate "$2" "$3" ;;
  check) check_main ;;
  *) exit 2 ;;
esac
