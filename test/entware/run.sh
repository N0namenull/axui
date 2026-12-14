#!/bin/sh
# Stage released ARM64 baselines and a current test build for the Docker router.
# KP_ENTWARE_ARCH=amd64 instead stages the current build against the real x64
# Entware feed and runs only the native ECH regression: the released update
# assets and the AdGuard fixture exist for ARM64 only.
set -eu

tags=$1
shift

arch=${KP_ENTWARE_ARCH:-arm64}
case "$arch" in
arm64)
    platform=linux/arm64
    feed=https://bin.entware.net/aarch64-k3.10
    goarch=arm64
    image=keenproxy-adguard-test-arm64
    ;;
amd64)
    platform=linux/amd64
    feed=https://bin.entware.net/x64-k3.2
    goarch=amd64
    image=amd64/debian:bookworm-slim
    ;;
*)
    echo "KP_ENTWARE_ARCH must be arm64 or amd64, got '$arch'" >&2
    exit 2
    ;;
esac

work=$(mktemp -d)
trap 'rm -rf "$work"' EXIT
trap 'exit 130' INT
trap 'exit 143' TERM
# Release downloads retry transient failures; checksum checks run once.
. test/entware/download.sh
fetch_release() {
    tag=$1
    manifest_sha=$2
    shift 2
    release="$work/releases/$tag"
    mkdir -p "$release"
    base="https://github.com/ordo-systems/keen-proxy/releases/download/$tag"
    download "$base/SHA256SUMS" "$release/SHA256SUMS"
    (cd "$release" && printf '%s  SHA256SUMS\n' "$manifest_sha" | shasum -a 256 -c -)
    for asset in keenproxy-linux-arm64 S99keenproxy install.sh "$@"; do
        download "$base/$asset" "$release/$asset"
        (cd "$release" && awk -v asset="$asset" '$2 == asset' SHA256SUMS | shasum -a 256 -c -)
    done
}

if [ "$arch" = arm64 ]; then
    # Pin the SHA256SUMS digests published by the GitHub release asset API.
    fetch_release v0.9.2 272fb8393c1b2c332bbf8ba719ac81d338bb79a8679666dafa39c2ac3d733506
    fetch_release v0.14.4 762699fe294bce0cf301964b7caf6c4f1fd6de775f380e3eba8f217e076f7f59 bootstrap.sh
fi

CGO_ENABLED=0 GOOS=linux GOARCH=$goarch "$@" build -tags "$tags" -o "$work/keenproxy" ./cmd/keenproxy
CGO_ENABLED=0 GOOS=linux GOARCH=$goarch "$@" build -o "$work/probe" ./test/netns/microprobe
CGO_ENABLED=0 GOOS=linux GOARCH=$goarch "$@" build -o "$work/peer" ./test/netns/sbserver
"$@" run ./test/memory/testdata/geoip "$work/geo-inputs"
geo_sums=$PWD/test/memory/testdata/geoip/SHA256SUMS
(cd "$work/geo-inputs" && shasum -a 256 -c "$geo_sums")
docker run --rm --init --privileged --platform "$platform" \
    -e "KP_ENTWARE_FEED=$feed" -e "KP_ENTWARE_ARCH=$arch" \
    -v "$work:/binaries:ro" -v "$PWD/test/entware:/work:ro" \
    -v "$PWD/test/netns/micro.sh:/micro.sh:ro" \
    -v "$PWD/test/entware/geo-service.sh:/platform-service.sh:ro" \
    -v "$PWD/tools/S99keenproxy:/platform-controller:ro" \
    debian:bookworm-slim sh /micro.sh entware
