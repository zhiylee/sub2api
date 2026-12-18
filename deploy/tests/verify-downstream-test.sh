#!/usr/bin/env bash
set -euo pipefail

root=$(cd "$(dirname "$0")/../.." && pwd)
tmp=$(mktemp -d)
trap 'rm -rf "$tmp"' EXIT
cd "$tmp"
export PATH="$tmp:$PATH" GITHUB_REPOSITORY=Example/sub2api RELEASE_TAG=v1.2.3-zy.4 RELEASE_SHA=abc
mkdir release-input
for arch in amd64 arm64; do
  echo "$arch" > "release-input/sub2api_1.2.3-zy.4_linux_$arch.tar.gz"
done

cat > gh <<'EOF'
#!/usr/bin/env bash
set -eu
if [[ "$1" == api ]]; then
  echo "$RELEASE_TAG"
  exit
fi
while [[ "$1" != --dir ]]; do shift; done
cp release-input/* "$2/"
cd "$2"
if [[ "$CASE" == different ]]; then echo corrupted >> *amd64.tar.gz; fi
sha256sum *.tar.gz > checksums.txt
if [[ "$CASE" == incomplete ]]; then sha256sum *amd64.tar.gz > checksums.txt; fi
EOF
cat > docker <<'EOF'
#!/usr/bin/env bash
set -eu
case "$4" in
  ghcr.io/example/sub2api:latest)
    if [[ "$CASE" == stale ]]; then echo old; else echo digest; fi ;;
  ghcr.io/example/sub2api:1.2.3-zy.4)
    jq -n --arg test "$CASE" '
      def config($sha): {config: {Labels: {
        "org.opencontainers.image.version": "1.2.3-zy.4", "org.opencontainers.image.revision": $sha
      }}};
      {manifest: {digest: "digest"}, image: {"linux/amd64": config("abc"),
        "linux/arm64": config(if $test == "wrong-sha" then "def" else "abc" end)}}
    ' ;;
  *) exit 2 ;;
esac
EOF
chmod +x gh docker

verify="$root/.github/release-tools/verify-downstream.sh"
CASE=ok bash "$verify"
for test in different incomplete wrong-sha stale; do
  if CASE="$test" bash "$verify" >/dev/null 2>&1; then
    echo "Verification accepted invalid release: $test" >&2
    exit 1
  fi
done
