#!/usr/bin/env bash
set -euo pipefail

revision=$(git rev-parse HEAD)
[[ $revision =~ ^[0-9a-f]{40}$ ]]
tags=$(git ls-remote --tags "https://github.com/$UPSTREAM_REPOSITORY.git" 'refs/tags/v*')
while read -r candidate commit; do
  if git merge-base --is-ancestor "$commit" "$revision" 2>/dev/null; then
    version=$candidate
    upstream=$(git rev-parse "$commit^{commit}")
    break
  fi
done < <(awk -F '[\t/]' '$4 ~ /^v[0-9]+\.[0-9]+\.[0-9]+(\^\{\})?$/ {sub(/\^\{\}$/, "", $4); print $4, $1}' <<<"$tags" | sort -k1,1Vr)
if [[ -z ${version:-} ]]; then
  echo "::error::No integrated upstream stable tag found."
  exit 1
fi

build=$(git ls-remote --tags "$GITHUB_SERVER_URL/$GITHUB_REPOSITORY.git" "refs/tags/$version-netstar.*" |
  bash .github/scripts/netstar-tag.sh "$version" "$revision")
bundle="$RUNNER_TEMP/netstar"
mkdir -p "$bundle"
git archive --format=tar.gz --prefix="netstar-$build/" -o "$bundle/source.tar.gz" "$revision"
cp NETSTAR-NOTICE.md "$bundle/"
{
  echo "NETSTAR_TAG=$build"
  echo "NETSTAR_VERSION=$version+netstar.${build##*.}"
  echo "NETSTAR_REVISION=$revision"
  echo "NETSTAR_SOURCE_ARCHIVE=$bundle/source.tar.gz"
} >> "$GITHUB_ENV"
{
  echo "NetStar $build"
  echo "Upstream $UPSTREAM_REPOSITORY $version $upstream"
  echo "Source $GITHUB_SERVER_URL/$GITHUB_REPOSITORY/tree/$revision"
  echo "Build $GITHUB_SERVER_URL/$GITHUB_REPOSITORY/actions/runs/$GITHUB_RUN_ID/attempts/$GITHUB_RUN_ATTEMPT"
} > "$bundle/BUILD.txt"
