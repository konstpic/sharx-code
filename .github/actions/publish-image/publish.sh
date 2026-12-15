#!/usr/bin/env bash
set -euo pipefail

images=(sharx sharxnode sharxbalancer)
dir=${1:?Missing artifact directory}
: "${REGISTRY_PREFIX:?Missing registry prefix}"
[[ "$REGISTRY_PREFIX" =~ ^[a-z0-9.-]+(:[0-9]+)?/[a-z0-9._-]+$ ]] || exit 1
[[ "$VERSION" =~ ^[0-9]+[.][0-9]+[.][0-9]+(-(beta|dev))?$ ]] || exit 1

case "$VERSION" in
  *-beta) channel=latest-beta; suffix=-beta ;;
  *-dev)  channel=latest-dev; suffix=-dev ;;
  *)      channel=latest; suffix='' ;;
esac

# Check the complete release before changing any tags in this registry.
for image in "${images[@]}"; do
  id=$(cat "$dir/$image.id")
  [[ "$id" =~ ^sha256:[0-9a-f]{64}$ ]]
  docker load --input "$dir/$image.tar"
  test "$(docker image inspect --format '{{.Id}}' "release-scan/$image:ci")" = "$id"
done

publish() {
  local image=$1 tag=$2 dest
  dest="$REGISTRY_PREFIX/$image:$tag"
  docker tag "$(cat "$dir/$image.id")" "$dest"
  docker push "$dest"
}

for image in "${images[@]}"; do publish "$image" "$VERSION"; done

# A rerun for a historical tag must never roll Watchtower back.
newest=$(git ls-remote --tags --refs origin |
  sed -nE "s|^.*refs/tags/v?([0-9]+[.][0-9]+[.][0-9]+$suffix)$|\\1|p" |
  sort -V | tail -n 1)
[[ -n "$newest" ]] || { echo "::error::No release tags found for $channel"; exit 1; }
if [[ "$newest" != "$VERSION" ]]; then
  echo "::warning::Skipping $channel for $VERSION. Newest tag in this channel is $newest"
  exit 0
fi
# Update agents before the panel, which initiates updates.
for image in sharxnode sharxbalancer sharx; do publish "$image" "$channel"; done
