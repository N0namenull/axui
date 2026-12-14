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
    image=axui-adguard-test-arm64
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
CGO_ENABLED=0 GOOS=linux GOARCH=$goarch "$@" build -tags "$tags" -o "$work/axui" ./cmd/axui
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
    -v "$PWD/tools/S99axui:/platform-controller:ro" \
    debian:bookworm-slim sh /micro.sh entware
