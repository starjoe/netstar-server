#!/usr/bin/env bash
set -euo pipefail

cd "$(dirname "$0")"
first=1111111111111111111111111111111111111111
second=2222222222222222222222222222222222222222
current=3333333333333333333333333333333333333333
refs="$first refs/tags/v1.2.3
$first refs/tags/v1.2.3-netstar.9
$second refs/tags/v1.2.3-netstar.10
$current refs/tags/v1.2.3-netstar.10^{}
$second refs/tags/v1.2.3-netstar.011
$second refs/tags/v1.2.3-netstar.19-rc
$second refs/tags/v1.2.30-netstar.50"

[[ $(bash netstar-tag.sh v1.2.3 "$first" </dev/null) == v1.2.3-netstar.1 ]]
[[ $(bash netstar-tag.sh v1.2.3 "$first" <<< "$refs") == v1.2.3-netstar.9 ]]
[[ $(bash netstar-tag.sh v1.2.3 "$current" <<< "$refs") == v1.2.3-netstar.10 ]]
[[ $(bash netstar-tag.sh v1.2.3 4444444444444444444444444444444444444444 <<< "$refs") == v1.2.3-netstar.11 ]]
[[ $(bash netstar-tag.sh v1.2.4 "$current" <<< "$refs") == v1.2.4-netstar.1 ]]
if bash netstar-tag.sh v1.2.3-rc.1 "$current" </dev/null; then exit 1; fi
if bash netstar-tag.sh v1.2.3 HEAD </dev/null; then exit 1; fi
