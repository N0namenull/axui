#!/usr/bin/env bash
# The private directory is never inside the site or passed to a package hook.
set -euo pipefail
keys=$(mktemp -d)
trap 'rm -rf "$keys"' EXIT
(
    umask 077
    printf '%s\n' "${FEED_USIGN_KEY:?}" > "$keys/axui.sec"
    printf '%s\n' "${FEED_APK_KEY:?}" > "$keys/axui.key"
)
unset FEED_USIGN_KEY FEED_APK_KEY
cp tools/packages/keys/{axui.pem,axui.pub} "$keys/"
if [[ ${1:-} == --check ]]; then
    printf '%s\n' 'AxUI package signing key check' > "$keys/challenge"
    usign -S -s "$keys/axui.sec" -m "$keys/challenge"
    usign -V -p "$keys/axui.pub" -m "$keys/challenge"
    openssl pkey -in "$keys/axui.key" -pubout | cmp - "$keys/axui.pem"
    exit 0
fi
python3 tools/packages/build.py "$RUNNER_TEMP/payload" "${RELEASE_TAG:?}" "$RUNNER_TEMP/site" "$keys"
# Keep matching source and notices available with each snapshot.
cp "$RUNNER_TEMP"/payload/{axui-notices.tar.gz,axui-source.tar.gz,BUILD_INFO.txt,SHA256SUMS} "$RUNNER_TEMP/site/"
