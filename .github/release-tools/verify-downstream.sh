#!/usr/bin/env bash
set -euo pipefail
: "${RELEASE_TAG:?}" "${RELEASE_SHA:?}" "${GITHUB_REPOSITORY:?}"

version=${RELEASE_TAG#v}
owner=${GITHUB_REPOSITORY%%/*}
image="ghcr.io/$(printf '%s' "$owner" | tr '[:upper:]' '[:lower:]')/sub2api"
tmp=$(mktemp -d)
trap 'rm -rf "$tmp"' EXIT

fail() {
  echo "::error::$*" >&2
  exit 1
}

# Check the same endpoint used by online updates. Latest may briefly lag publication.
for delay in 0 3 6; do
  sleep "$delay"
  latest=$(gh api "repos/$GITHUB_REPOSITORY/releases/latest" \
    --jq 'select(.draft == false and .prerelease == false).tag_name')
  [[ "$latest" == "$RELEASE_TAG" ]] && break
done
[[ "$latest" == "$RELEASE_TAG" ]] || fail "Expected Latest $RELEASE_TAG, got $latest"

amd64="sub2api_${version}_linux_amd64.tar.gz"
arm64="sub2api_${version}_linux_arm64.tar.gz"
gh release download "$RELEASE_TAG" --repo "$GITHUB_REPOSITORY" --dir "$tmp" \
  --pattern checksums.txt --pattern "$amd64" --pattern "$arm64"
for file in "$amd64" "$arm64"; do
  cmp "release-input/$file" "$tmp/$file" || fail "Published archive differs from build: $file"
  expected=$(awk -v file="$file" '$2 == file { print $1 }' "$tmp/checksums.txt")
  actual=$(sha256sum "$tmp/$file")
  [[ "$expected" == "${actual%% *}" ]] || fail "Missing or incorrect SHA256 for $file"
  echo "Verified $file $expected"
done

docker buildx imagetools inspect "$image:$version" --format '{{json .}}' > "$tmp/image.json"
jq -e --arg version "$version" --arg sha "$RELEASE_SHA" '
  all(.image["linux/amd64", "linux/arm64"];
    .config.Labels["org.opencontainers.image.version"] == $version and
    .config.Labels["org.opencontainers.image.revision"] == $sha)
' "$tmp/image.json" >/dev/null || fail "Missing or mismatched Linux image for $RELEASE_TAG ($RELEASE_SHA)"
digest=$(jq -er '.manifest.digest' "$tmp/image.json")
latest_digest=$(docker buildx imagetools inspect "$image:latest" --format '{{.Manifest.Digest}}')
[[ "$digest" == "$latest_digest" ]] || fail "$image:latest points to $latest_digest, expected $digest"
echo "Verified $image:$version and latest ($digest)"
