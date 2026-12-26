#!/usr/bin/env bash
# Exercise the release policy without credentials or network access.
set -euo pipefail
cd "$(dirname "$0")/.."
tmp=$(mktemp -d)
trap 'rm -rf "$tmp"' EXIT
export PATH="$tmp:$PATH" LOG="$tmp/pushes" REGISTRY_PREFIX=docker.io/konstpic
export ID="sha256:$(printf 'a%.0s' {1..64})"
for img in sharx sharxnode sharxbalancer; do echo "$ID" > "$tmp/$img.id"; done
cat > "$tmp/docker" <<'STUB'
#!/usr/bin/env bash
case "$1" in
  load|tag) ;;
  image) echo "$ID" ;;
  push) echo "$2" >> "$LOG"; [[ "$2" != "${FAIL_TAG:-}" ]] ;;
  *) exit 99 ;;
esac
STUB
cat > "$tmp/git" <<'STUB'
#!/usr/bin/env bash
printf 'abc\trefs/tags/%s\n' v2.9.9 v2.15.3 2.15.4-beta v2.16.0-dev
STUB
chmod +x "$tmp/docker" "$tmp/git"
publish() {
  : > "$LOG"
  VERSION=$1 bash .github/actions/publish-image/publish.sh "$tmp"
}
check() {
  publish "$1"
  diff -u "$LOG" - <<EOF
$REGISTRY_PREFIX/sharx:$1
$REGISTRY_PREFIX/sharxnode:$1
$REGISTRY_PREFIX/sharxbalancer:$1
$REGISTRY_PREFIX/sharxnode:$2
$REGISTRY_PREFIX/sharxbalancer:$2
$REGISTRY_PREFIX/sharx:$2
EOF
}
for REGISTRY_PREFIX in docker.io/konstpic harbor.example.org/sharx; do
  check 2.15.3 latest
  check 2.15.4-beta latest-beta
  check 2.16.0-dev latest-dev
  publish 2.9.9
  test "$(wc -l < "$LOG")" -eq 3
  ! grep -q ':latest' "$LOG"
done
if FAIL_TAG="$REGISTRY_PREFIX/sharxnode:2.15.3" publish 2.15.3; then exit 1; fi
test "$(wc -l < "$LOG")" -eq 2
if publish 2.16.0-rc; then exit 1; fi
test ! -s "$LOG"
echo "sha256:$(printf 'b%.0s' {1..64})" > "$tmp/sharxnode.id"
if publish 2.15.3; then exit 1; fi
test ! -s "$LOG"
echo "Release tag tests passed"

# A skipped or failed optional mirror must not advertise nonexistent images.
for mirror in false true; do
  RUNNER_TEMP="$tmp" RELEASE_TAG=v2.17.6 VERSION=2.17.6 ON_HUB=true \
    ON_HARBOR="$mirror" HARBOR_HOST=harbor.example.org HARBOR_PROJECT=sharx \
    python3 .github/render-release.py
  test "$(grep -c '^docker pull docker.io/konstpic/' "$tmp/release-notes.md")" -eq 3
  if [[ "$mirror" == true ]]; then
    test "$(grep -c '^docker pull harbor.example.org/sharx/' "$tmp/release-notes.md")" -eq 3
  else
    ! grep -q '^docker pull harbor.example.org/' "$tmp/release-notes.md" || exit 1
  fi
done
