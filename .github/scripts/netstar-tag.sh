#!/usr/bin/env bash
set -euo pipefail

version=$1 revision=$2
[[ $version =~ ^v(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)$ ]]
[[ $revision =~ ^[0-9a-f]{40}$ ]]
prefix="refs/tags/$version-netstar."
highest=0
existing=0
while read -r sha ref; do
  [[ $ref == "$prefix"* ]] || continue
  number=${ref#"$prefix"}
  number=${number%'^{}'}
  [[ $number =~ ^[1-9][0-9]*$ ]] || continue
  [[ $sha =~ ^[0-9a-f]{40}$ && ${#number} -le 18 ]]
  if (( number > highest )); then highest=$number; fi
  if [[ $sha == "$revision" ]] && (( number > existing )); then existing=$number; fi
done
printf '%s-netstar.%d\n' "$version" "$((existing ? existing : highest + 1))"
