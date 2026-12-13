#!/usr/bin/env bash
set -euo pipefail

manifest=$1 build=$2
site="$GITHUB_SERVER_URL/$GITHUB_REPOSITORY"
url=$(awk '$1 == "Build" {print $2}' "$manifest")
attempt=${url##*/}
[[ $attempt =~ ^[1-9][0-9]*$ && $url == "$site/actions/runs/$GITHUB_RUN_ID/attempts/$attempt" ]]
if [[ $UPSTREAM_REPOSITORY == netbirdio/dashboard ]]; then
  services=(dashboard)
else
  services=(server events)
fi
for service in "${services[@]}"; do
  image="netstar-$service:$build"
  digest=$(awk -v image="$image" '$1 == image {print $2}' "$manifest")
  [[ $digest =~ ^sha256:[a-f0-9]{64}$ ]]
  printf -- '- [%s](%s) · `%s`\n' "$image" "$url" "$digest"
done
