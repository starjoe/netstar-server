#!/usr/bin/env bash
# Publish only the bundle built from the protected branch in this run.
set -euo pipefail

api="repos/$GITHUB_REPOSITORY"
site="$GITHUB_SERVER_URL/$GITHUB_REPOSITORY"
revision=$(git rev-parse HEAD)
[[ $revision == "$BUILD_REVISION" ]]
tag=$BUILD_TAG
[[ $tag =~ ^(v[0-9]+\.[0-9]+\.[0-9]+)-netstar\.[1-9][0-9]*$ ]]
version=${BASH_REMATCH[1]}
ref="refs/tags/$tag"

existing=$(gh api --paginate "$api/releases?per_page=100" \
  --jq ".[] | select(.tag_name == \"$tag\") | [.id,.draft,.target_commitish] | @tsv")
if [[ -n $existing ]]; then
  [[ $existing != *$'\n'* ]] || { echo "::error::Multiple releases use $tag."; exit 1; }
  read -r id draft target <<< "$existing"
  if [[ $draft == false ]]; then
    [[ $(gh api "$api/commits/$ref" --jq .sha) == "$revision" ]] || { echo "::error::$tag belongs to another commit."; exit 1; }
    echo "$tag is already published. Keeping its tag, notes and assets."
    exit 0
  fi
  [[ $draft == true && $target == "$revision" ]] || { echo "::error::Conflicting draft for $tag."; exit 1; }
fi

latest=$(gh api "repos/$UPSTREAM_REPOSITORY/releases/latest" --jq .tag_name)
if [[ $version != "$latest" ]]; then
  echo "The latest upstream release is $latest. Skipping $tag."
  exit 0
fi
upstream=$(gh api "repos/$UPSTREAM_REPOSITORY/commits/$version" --jq .sha)
[[ $upstream =~ ^[0-9a-f]{40}$ && $revision != "$upstream" ]]
[[ $(gh api "$api/compare/$upstream...$revision" --jq .status) == ahead ]]
marker="<!-- selfhost-release $UPSTREAM_REPOSITORY $upstream -->"
if [[ -n $existing ]]; then
  body=$(gh api "$api/releases/$id" --jq '.body // ""')
  [[ $body == *"$marker"* ]] || { echo "::error::Unmanaged draft for $tag."; exit 1; }
fi

bundle="$RUNNER_TEMP/release"
gh run download "$GITHUB_RUN_ID" --repo "$GITHUB_REPOSITORY" --name "$ARTIFACT" --dir "$bundle"
files=("$ARCHIVE" source.tar.gz BUILD.txt NETSTAR-NOTICE.md SHA256SUMS)
(
  cd "$bundle"
  sha256sum -c SHA256SUMS
  [[ $(git get-tar-commit-id < <(gzip -dc source.tar.gz)) == "$revision" ]]
  grep -Fxq "NetStar $BUILD_TAG" BUILD.txt
  grep -Fxq "Upstream $UPSTREAM_REPOSITORY $version $upstream" BUILD.txt
  grep -Fxq "Source $site/tree/$revision" BUILD.txt
)
images=$(bash .github/scripts/netstar-images.sh "$bundle/BUILD.txt" "$BUILD_TAG")
notes="$RUNNER_TEMP/release-notes.md"
gh api --paginate "$api/releases?per_page=100" \
  --jq ".[] | select(.draft == false and .prerelease == false and ((.body // \"\") | contains(\"<!-- selfhost-release $UPSTREAM_REPOSITORY \"))) | .tag_name" |
  python3 .github/scripts/netstar-notes.py "$tag" "$revision" "$upstream" > "$notes"
cat >> "$notes" <<EOF

## 下载与校验 · Linux amd64

Server 和 Events 请使用同一次构建的配套镜像，部署在同一台主机上。邮件找回默认关闭。将本页 **Assets** 下的 5 个发布附件放在同一目录，校验通过后再导入镜像。

\`\`\`sh
sha256sum -c SHA256SUMS && docker load -i $ARCHIVE
\`\`\`

Download all five assets into one directory. Run the matching Server and Events images on one host. Email recovery is opt-in.

\`BUILD.txt\` 记录构建信息和镜像摘要，\`source.tar.gz\` 包含对应源码和构建脚本。导入后请按[中文升级指南]($site/blob/$revision/README.zh-CN.md)更新容器。

<details>
<summary>构建记录与镜像摘要 · Image digests</summary>

<!-- netstar-images -->
$images
<!-- /netstar-images -->

</details>

### 源码与许可 · Source and licenses

NetStar Server and Events $tag are maintained by $GITHUB_REPOSITORY_OWNER on NetBird $version. Matching source and build scripts are in \`source.tar.gz\`.

- [中文使用说明]($site/blob/$revision/README.zh-CN.md) · [Installation and upgrade]($site/blob/$revision/README.md)
- [Upstream $version]($GITHUB_SERVER_URL/$UPSTREAM_REPOSITORY/releases/tag/$version) · \`$upstream\`
- [NetStar source]($site/tree/$revision) · \`$revision\` · [Changes from upstream]($site/compare/$upstream...$revision)
- [Management and Events AGPLv3]($site/blob/$revision/management/LICENSE) · [Combined AGPLv3]($site/blob/$revision/combined/LICENSE) · [BSD-3-Clause]($site/blob/$revision/LICENSE) · [Copyright and modification notices]($site/blob/$revision/NETSTAR-NOTICE.md)

$marker
EOF

[[ $(gh api "$api/git/ref/heads/selfhost-traffic" --jq .object.sha) == "$revision" ]]
if [[ -z $(gh api "$api/git/matching-refs/tags/$tag" --jq ".[] | select(.ref == \"$ref\") | .ref") ]]; then
  gh api --method POST "$api/git/refs" -f ref="$ref" -f sha="$revision" --silent
fi
[[ $(gh api "$api/commits/$ref" --jq .sha) == "$revision" ]]

fields=(-f tag_name="$tag" -f target_commitish="$revision" -f name="$tag · NetStar Server & Events"
  -F draft=true -F prerelease=false -F body="@$notes")
if [[ -z $existing ]]; then
  id=$(gh api --method POST "$api/releases" "${fields[@]}" --jq .id)
else
  gh api --method PATCH "$api/releases/$id" "${fields[@]}" --silent
fi
(
  cd "$bundle"
  gh release upload "$tag" "${files[@]}" --clobber --repo "$GITHUB_REPOSITORY"
  assets=$(gh api "$api/releases/$id" --jq '.assets[] | [.name, .digest] | @tsv')
  for file in "${files[@]}"; do
    digest=$(sha256sum "$file")
    grep -Fxq "$file"$'\t'"sha256:${digest%% *}" <<< "$assets"
  done
)

[[ $(gh api "$api/git/ref/heads/selfhost-traffic" --jq .object.sha) == "$revision" ]]
[[ $(gh api "repos/$UPSTREAM_REPOSITORY/releases/latest" --jq .tag_name) == "$version" ]]
[[ $(gh api "$api/commits/$ref" --jq .sha) == "$revision" ]]
gh api --method PATCH "$api/releases/$id" -f tag_name="$tag" -f target_commitish="$revision" \
  -F draft=false -F prerelease=false -f make_latest=true --jq .html_url
