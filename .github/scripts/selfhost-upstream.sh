#!/usr/bin/env bash
set -euo pipefail

# Only this script and the workflow on the base branch run with write access.
# Candidate code is tested by a separate job with a read-only token.
status_context=selfhost/upstream-compatibility
actions_url="$GITHUB_SERVER_URL/$GITHUB_REPOSITORY/actions/runs/$GITHUB_RUN_ID"

status() {
  gh api "repos/$GITHUB_REPOSITORY/statuses/$1" --method POST \
    -f state="$2" -f context="$status_context" -f description="$3" \
    -f target_url="$actions_url" --silent
}

output() {
  printf '%s=%s\n' "$1" "$2" >> "$GITHUB_OUTPUT"
}

ref_sha() {
  gh api "repos/$GITHUB_REPOSITORY/git/ref/heads/$SYNC_BASE" --jq .object.sha
}

pr_data() {
  gh api "repos/$GITHUB_REPOSITORY/pulls/$1"
}

validate_sha() {
  [[ $1 =~ ^[0-9a-f]{40}$ ]]
}

# Routine polling needs only the Releases and Compare APIs. The compare
# shortcut avoids cloning the repository whenever there is no new release.
discover() {
  local tag release_sha base relation open
  if [[ ${VERIFY_CURRENT:-false} == true || -n ${PULL_REQUEST:-} ]]; then
    output fetch_source true
    return
  fi
  open=$(gh api "repos/$GITHUB_REPOSITORY/pulls" --method GET \
    -f state=open -f base="$SYNC_BASE" --paginate \
    --jq '.[] | select(.head.ref | startswith("upstream-sync/")) | .number')
  if [[ -n $open ]]; then
    echo "An upstream pull request is open. Resolve or close it before checking for another release."
    return
  fi
  tag=$(gh api "repos/$UPSTREAM_REPOSITORY/releases/latest" --jq .tag_name)
  if [[ ! $tag =~ ^v[0-9]+\.[0-9]+\.[0-9]+$ ]]; then
    echo "The latest upstream release does not have a stable version tag."
    return
  fi
  release_sha=$(gh api "repos/$UPSTREAM_REPOSITORY/commits/$tag" --jq .sha)
  validate_sha "$release_sha"
  base=$(ref_sha)
  validate_sha "$base"
  relation=$(gh api "repos/$GITHUB_REPOSITORY/compare/$release_sha...$base" --jq .status 2>/dev/null) || relation=
  if [[ $relation == ahead || $relation == identical ]]; then
    echo "The working branch already includes $tag."
    return
  fi
  output tag "$tag"
  output release_sha "$release_sha"
  output fetch_source true
}

retry_pr() {
  local pr=$1 base metadata sha head draft author may_merge=false
  [[ $pr =~ ^[1-9][0-9]*$ ]] || { echo "Enter a pull request number." >&2; return 1; }
  metadata=$(pr_data "$pr")
  jq -e --arg base "$SYNC_BASE" '.state == "open" and .base.ref == $base' <<< "$metadata" > /dev/null
  sha=$(jq -er .head.sha <<< "$metadata")
  head=$(jq -er .head.ref <<< "$metadata")
  if [[ $head == upstream-preview/* ]]; then
    echo "Preview branches cannot enter the stable release workflow." >&2
    return 1
  fi
  draft=$(jq -er '.draft | tostring' <<< "$metadata")
  author=$(jq -er .user.login <<< "$metadata")
  base=$(ref_sha)
  validate_sha "$sha"
  validate_sha "$base"
  git fetch origin "refs/pull/$pr/head"
  [[ $(git rev-parse FETCH_HEAD) == "$sha" ]]
  if ! git merge-base --is-ancestor "$base" "$sha"; then
    echo "Update the PR branch with $SYNC_BASE before running compatibility checks." >&2
    return 1
  fi
  if [[ $head == upstream-sync/* && $author == 'github-actions[bot]' && $draft == false ]]; then
    may_merge=true
  fi
  status "$sha" pending "Compatibility tests are running."
  output pr "$pr"
  output sha "$sha"
  output base "$base"
  output may_merge "$may_merge"
}

prepare() {
  local tag branch base sha release_sha existing draft=false message run_tests=true number tree
  if [[ ${VERIFY_CURRENT:-false} == true ]]; then
    [[ -z ${PULL_REQUEST:-} ]] || { echo "Choose either the default branch or a pull request." >&2; return 1; }
    output sha "$(git rev-parse HEAD)"
    return
  fi
  if [[ -n ${PULL_REQUEST:-} ]]; then
    retry_pr "$PULL_REQUEST"
    return
  fi
  tag=$RELEASE_TAG
  [[ $tag =~ ^v[0-9]+\.[0-9]+\.[0-9]+$ ]]
  validate_sha "$RELEASE_SHA"
  branch="upstream-sync/$tag"
  base=$(git rev-parse HEAD)
  validate_sha "$base"
  [[ $(ref_sha) == "$base" ]] || { echo "The base branch moved. Run the release check again." >&2; return 1; }

  existing=$(gh api "repos/$GITHUB_REPOSITORY/pulls" --method GET \
    -f state=all -f base="$SYNC_BASE" -f head="$GITHUB_REPOSITORY_OWNER:$branch" \
    --jq '.[0].number // empty')
  if [[ -n $existing ]]; then
    echo "Upstream $tag has already been processed in PR #$existing."
    return
  fi

  git fetch --no-tags "https://github.com/$UPSTREAM_REPOSITORY.git" "refs/tags/$tag"
  release_sha=$(git rev-parse 'FETCH_HEAD^{commit}')
  [[ $release_sha == "$RELEASE_SHA" ]] || { echo "The release changed during preparation." >&2; return 1; }
  if git merge-base --is-ancestor "$release_sha" "$base"; then
    echo "The working branch already includes $tag."
    return
  fi

  git config user.name 'github-actions[bot]'
  git config user.email '41898282+github-actions[bot]@users.noreply.github.com'
  if tree=$(bash .github/scripts/selfhost-preview.sh tree "$base" "$release_sha"); then
    sha=$(git commit-tree "$tree" -p "$base" -p "$release_sha" -m "[self-hosted] Merge upstream $tag")
    message="Compatibility tests of the merged source run in [GitHub Actions]($actions_url)."
  else
    if [[ $? != 1 ]]; then
      echo "The upstream merge failed before it produced a conflict." >&2
      return 1
    fi
    sha=$release_sha
    draft=true
    run_tests=false
    message="Git detected merge conflicts with $SYNC_BASE. This PR is a draft. Resolve the conflicts on the PR branch and rerun the workflow for its number."
  fi

  # A rejected push leaves the existing branch in place for a maintainer.
  git push origin "$sha:refs/heads/$branch"
  if [[ $run_tests == true ]]; then
    status "$sha" pending "Compatibility tests are running."
  else
    status "$sha" failure "Merge conflicts require review."
  fi

  number=$(gh api "repos/$GITHUB_REPOSITORY/pulls" --method POST \
    -f base="$SYNC_BASE" -f head="$branch" -F draft="$draft" \
    -f title="[self-hosted] Merge upstream $tag" \
    -f body="$(printf 'Upstream release [%s](https://github.com/%s/releases/tag/%s).\n\n%s\n' \
      "$tag" "$UPSTREAM_REPOSITORY" "$tag" "$message")" --jq .number)
  printf 'Upstream release: %s. Pull request: #%s.\n' "$tag" "$number" >> "$GITHUB_STEP_SUMMARY"
  if [[ $run_tests == false ]]; then
    echo "::error::Upstream $tag has conflicts. See draft PR #$number."
    return 1
  fi
  output pr "$number"
  output sha "$sha"
  output base "$base"
  output may_merge true
}

report() {
  local metadata current_head current_base merged_sha
  validate_sha "$TESTED_SHA"
  validate_sha "$TESTED_BASE"
  metadata=$(pr_data "$PR_NUMBER")
  current_head=$(jq -er .head.sha <<< "$metadata")
  current_base=$(ref_sha)
  if [[ $(jq -er .state <<< "$metadata") != open || $(jq -er .base.ref <<< "$metadata") != "$SYNC_BASE" || $current_head != "$TESTED_SHA" ]]; then
    echo "The pull request changed during testing. Its current head will need its own checks."
    return
  fi
  if [[ $current_base != "$TESTED_BASE" ]]; then
    status "$TESTED_SHA" failure "The base branch changed. Update the PR and rerun the workflow."
    return 1
  fi
  if [[ $TEST_RESULT != success ]]; then
    status "$TESTED_SHA" failure "Compatibility tests did not pass."
    return 1
  fi
  status "$TESTED_SHA" success "Compatibility tests passed."
  if [[ $SYNC_AUTO_MERGE == true && $MAY_MERGE == true && $(jq -r .draft <<< "$metadata") == false ]]; then
    merged_sha=$(gh api "repos/$GITHUB_REPOSITORY/pulls/$PR_NUMBER/merge" --method PUT \
      -f merge_method=merge -f sha="$TESTED_SHA" --jq 'select(.merged) | .sha')
    validate_sha "$merged_sha"
    output merged_sha "$merged_sha"
  fi
}

case "${1:-}" in
  discover) discover ;;
  prepare) prepare ;;
  report) report ;;
  *) echo "Unknown upstream sync command" >&2; exit 2 ;;
esac
