#!/usr/bin/env bash
set -euo pipefail

script="$(cd "$(dirname "$0")" && pwd)/netstar-notes.py"
export GITHUB_SERVER_URL=https://github.com GITHUB_REPOSITORY=example/fork UPSTREAM_REPOSITORY=example/upstream
export GIT_AUTHOR_NAME=Test GIT_AUTHOR_EMAIL=test@example.invalid
export GIT_COMMITTER_NAME=$GIT_AUTHOR_NAME GIT_COMMITTER_EMAIL=$GIT_AUTHOR_EMAIL
sandbox=$(mktemp -d)
trap 'rm -rf "$sandbox"' EXIT
cd "$sandbox"
git init -q
git config core.autocrlf false

commit() {
  echo "$2" > source
  git add source
  git commit-tree "$(git write-tree)" "$@"
}

upstream=$(commit -m Original)
first=$(commit -m "First feature" -p "$upstream")
git tag v1.0.0 "$first"
notes=$(python3 "$script" v1.0.0-netstar.1 "$first" "$upstream" </dev/null)
[[ $notes == *"First feature"* && $notes != *Original* && $notes == *"compare/$upstream..."* ]]

feature=$(commit -m 'Merge pull request #14 from example/update' -m '[self-hosted] Edit profiles' -p "$first")
git tag -a v1.0.0-netstar.9 "$feature" -m Published
draft=$(commit -m 'Fix `name` [link](unsafe) $(touch executed) (#15)' -p "$feature")
git tag v1.0.0-netstar.10 "$draft"
official=$(commit -m 'Improve tables (#39)' -p "$upstream")
git tag v1.1.0 "$official"
head=$(commit -m '[self-hosted] Merge upstream v1.1.0' -p "$draft" -p "$official")
notes=$(python3 "$script" v1.0.0-netstar.9 "$feature" "$upstream" <<< v1.0.0)
[[ $notes == *'compare/v1.0.0...'* && $notes == *"Edit profiles"* && $notes == *"fork/pull/14"* ]]
[[ $notes != *"First feature"* && $notes != *"Merge pull"* ]]

published=$'v1.1.0\nv1.0.0-netstar.9\nv1.0.0\nv1.0.0-netstar.010'
notes=$(python3 "$script" v1.1.0-netstar.1 "$head" "$official" <<< "$published")
[[ $notes == *"compare/v1.0.0-netstar.9..."* && $notes == *"fork/pull/15"* ]]
[[ $notes == *"Improve tables"* && $notes == *"upstream/pull/39"* && $notes != *"Edit profiles"* ]]
[[ $notes != *'`name`'* && $notes != *'Merge upstream'* && ! -e executed ]]

file=.github/release-notes/v1.1.0-netstar.1.md
mkdir -p "$(dirname "$file")"
echo '本版升级提示' > "$file"
git add "$file"
curated=$(git commit-tree "$(git write-tree)" -p "$head" -m Documentation)
echo 'uncommitted text' > "$file"
notes=$(python3 "$script" v1.1.0-netstar.1 "$curated" "$official" <<< "$published")
[[ $notes == *'本版升级提示'* && $notes != *'uncommitted'* && $notes != *'Improve tables'* ]]
[[ $notes == *'compare/v1.0.0-netstar.9...'* && $notes == *'upstream/releases/tag/v1.1.0'* ]]
git tag v1.1.0-netstar.1 "$head"
notes=$(python3 "$script" v1.1.0-netstar.2 "$curated" "$official" <<< v1.1.0-netstar.1)
[[ $notes == *'compare/v1.1.0-netstar.1...'* && $notes != *'本版升级提示'* && $notes != *'Improve tables'* ]]
[[ $notes != *Documentation* ]]
echo '<!-- netstar-images -->' > "$file"
git add "$file"
invalid=$(git commit-tree "$(git write-tree)" -p "$curated" -m Invalid)
if python3 "$script" v1.1.0-netstar.1 "$invalid" "$official" </dev/null 2>error.log; then exit 1; fi
grep -Fq 'Invalid release notes' error.log
