#!/usr/bin/env bash
set -euo pipefail

script="$(cd "$(dirname "$0")" && pwd)/selfhost-preview.sh"
sandbox=$(mktemp -d)
trap 'rm -rf "$sandbox"' EXIT
cd "$sandbox"
git init -q -b base
git config user.name "Preview test"
git config user.email "preview@example.invalid"
git config core.autocrlf false

commit() {
  git add .
  git commit -qm "$1"
  git rev-parse HEAD
}

expect_status() {
  local expected=$1 actual=0
  shift
  bash "$script" "$@" > result.log || actual=$?
  if [[ $actual != "$expected" ]]; then
    echo "Expected $expected, got $actual for $*" >&2
    exit 1
  fi
}

mkdir src
echo result.log > .gitignore
echo original > src/label
common=$(commit common)
echo local > src/label
fork=$(commit fork)
git switch -qc official "$common"
echo release > version
clean=$(commit release)
echo upstream > src/label
main=$(commit upstream)
git switch -q base
expect_status 0 tree "$fork" "$common"
[[ $(<result.log) == "$(git rev-parse "$fork^{tree}")" ]]
expect_status 0 tree "$fork" "$clean"
[[ $(git show "$(<result.log):version") == release ]]
expect_status 1 tree "$fork" "$main"
expect_status 2 tree "$fork" 0000000000000000000000000000000000000000

git switch -qc preview
echo combined > src/label
echo unapproved > extra
git add .
preview=$(git commit-tree "$(git write-tree)" -p "$fork" -p "$main" -m preview)
echo '<<<<<<< unresolved' > src/label
git add src/label
broken=$(git commit-tree "$(git write-tree)" -p "$fork" -p "$main" -m broken)
git commit -qm fixture
git switch -q base
mkdir .github
echo "$broken" > .github/upstream-preview
unresolved=$(commit unresolved)
expect_status 1 tree "$unresolved" "$main"
echo "$preview" > .github/upstream-preview
approved=$(commit approved)
git switch -q official
echo stable > version
release=$(commit stable)
git switch -q base
expect_status 0 tree "$approved" "$release"
tree=$(<result.log)
[[ $(git show "$tree:src/label") == combined ]]
[[ $(git show "$tree:version") == stable ]]
[[ $(git show "$tree:.github/upstream-preview") == "$preview" ]]
[[ -z $(git ls-tree "$tree" -- extra) ]]
[[ -z $(git status --porcelain) ]]

git switch -qc patch "$clean"
echo upstream > src/label
echo backport > version
backport=$(commit patch)
expect_status 1 tree "$approved" "$backport"
git switch -q official
echo changed > src/label
changed=$(commit changed)
expect_status 1 tree "$approved" "$changed"
git switch -q base
second=$(git commit-tree "$preview^{tree}" -p "$approved" -p "$changed" -m second)
printf '%s\n' "$second" > .github/upstream-preview
replaced=$(commit replaced)
expect_status 0 tree "$replaced" "$changed"
expect_status 1 tree "$replaced" "$release"
for order in "$preview $second" "$second $preview"; do
  printf '%s\n' $order > .github/upstream-preview
  both=$(commit both)
  for target in "$release" "$changed"; do
    expect_status 0 tree "$both" "$target"
    [[ $(git show "$(<result.log):src/label") == combined ]]
  done
  expect_status 1 tree "$both" "$backport"
done
echo later > src/label
later=$(commit later)
expect_status 1 tree "$later" "$main"
echo "$fork" > .github/upstream-preview
invalid=$(commit invalid)
expect_status 1 tree "$invalid" "$main"
unrelated=$(git commit-tree "$(git write-tree)" -m unrelated)
expect_status 2 tree "$approved" "$unrelated"
echo "Preview, stable release and fallback checks passed."
