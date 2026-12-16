#!/usr/bin/env bash
# Usage: bash test/packages/smoke.sh SITE OLD_SITE (Linux amd64, Docker cgroup v2).
# Both snapshots must be signed with the same disposable test keys.
set -euo pipefail
[[ $# == 2 ]] || { echo "usage: $0 SITE OLD_SITE" >&2; exit 2; }
site=$(realpath "$1")
old=$(realpath "$2")
smoke=$(realpath "$(dirname "$0")/smoke")
current=$(<"$site/version.txt")
previous=$(<"$old/version.txt")
[[ $current =~ ^v[0-9]+\.[0-9]+\.[0-9]+$ && $previous =~ ^v[0-9]+\.[0-9]+\.[0-9]+$ ]]
[[ $current != "$previous" ]]
printf '%s\n' "$previous" "$current" | sort -VC
for key in axui.pem axui.pub; do cmp "$site/keys/$key" "$old/keys/$key"; done
[[ $(docker version --format '{{.Server.Os}}/{{.Server.Arch}}') == linux/amd64 ]]
work=$(mktemp -d)
images=()
container=
cleanup() {
    local rc=$?
    trap - EXIT
    if [[ -n $container ]]; then docker rm -f "$container" >/dev/null || rc=1; fi
    for id in "${images[@]}"; do docker image rm "$id" >/dev/null || rc=1; done
    rm -rf "$work" || rc=1
    exit "$rc"
}
trap cleanup EXIT
trap 'exit 130' INT
trap 'exit 143' TERM
bash "$smoke/fixtures.sh" "$work"

# Pin the disposable key in a test copy. Only the download boundary is offline.
fingerprint=$(sha256sum "$site/keys/axui.pem" | cut -d' ' -f1)
sed "s/2261ff4b6814c696f8e1e03fbeec3a698e1ddc2fc9021ba2514bf6b136ed98b8/$fingerprint/" \
    tools/packages/axui-entware.sh > "$work/entware/client.sh"

# Construct a valid index with a foreign signer, keeping the real signed package.
openssl genpkey -algorithm EC -pkeyopt ec_paramgen_curve:prime256v1 -out "$work/foreign.key"
APK_CONFIG=/dev/null apk mkndx --keys-dir "$site/keys" --sign-key "$work/foreign.key" \
    --output "$work/apk/packages.adb" "$site/openwrt/25.12/x86_64/"*.apk

for release in 24 25; do
    image=$(docker import --platform linux/amd64 --change "LABEL axui.packages.owner=${work##*/}" "$work/$release.tar.gz")
    images+=("$image")
done

run() {
    local mode=$1 feed=$2 image=$3 rc=0 killed
    echo "=== $feed: $previous -> $current -> $previous ==="
    # Keep PID 1 idle, so the transaction's peak and OOM counters remain readable
    # even if a package manager or one of its hooks fails.
    container=$(docker create -i --platform linux/amd64 --network none --cgroupns private \
        --memory=128m --memory-swap=128m \
        --mount "type=bind,src=$smoke,dst=/smoke,readonly" \
        --mount "type=bind,src=$work/$mode,dst=/deps,readonly" \
        --mount "type=bind,src=$site/keys,dst=/keys,readonly" \
        --mount "type=bind,src=$site/$feed,dst=/current,readonly" \
        --mount "type=bind,src=$old/$feed,dst=/previous,readonly" "$image" /bin/sh)
    docker start "$container" >/dev/null
    docker exec "$container" /bin/sh /smoke/router.sh "$mode" "${previous#v}" "${current#v}" || rc=$?
    killed=$(docker inspect --format '{{.State.OOMKilled}}' "$container")
    echo "$feed OOMKilled=$killed"
    docker exec -i "$container" /bin/sh -eu <<'EOF'
cd /sys/fs/cgroup
peak=$(cat memory.peak)
echo "memory.peak=$peak bytes memory.max=$(cat memory.max) memory.swap.max=$(cat memory.swap.max)"
cat memory.events
[ "$peak" -gt 0 ]
grep -qx 'oom 0' memory.events
grep -qx 'oom_kill 0' memory.events
EOF
    [[ $killed == false ]]
    docker rm -f "$container" >/dev/null
    container=
    return "$rc"
}

run entware entware/x64-k3.2 "${images[0]}"
run opkg openwrt/24.10/x86_64 "${images[0]}"
run apk openwrt/25.12/x86_64 "${images[1]}"
