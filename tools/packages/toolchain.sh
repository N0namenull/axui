#!/usr/bin/env bash
# Install the standalone feed tools into a private CI directory, never the host root.
set -euo pipefail
bin=$(realpath -m "$1")
mkdir -p "$bin"
work=$(mktemp -d)
trap 'rm -rf "$work"' EXIT
cd "$work"
rev=c4c72b1b07945ee192361dc751291a7c98d6adcd
curl -fsSL --proto '=https' "https://codeload.github.com/openwrt/usign/tar.gz/$rev" -o usign.tar.gz
printf '%s  usign.tar.gz\n' d647f4978f56a159fe29c6888fadb1c008d0be52168c3215338f14bc47a3ae25 | sha256sum -c -
tar -xzf usign.tar.gz
cmake -S "usign-$rev" -B build -DUSE_LIBUBOX=OFF
cmake --build build
install -m 755 build/usign "$bin/usign"

curl -fsSL --proto '=https' https://dl-cdn.alpinelinux.org/alpine/v3.23/main/x86_64/apk-tools-static-3.0.12-r0.apk -o apk-tools.apk
printf '%s  apk-tools.apk\n' fcae260cc4d023fa49bb1f525e9acfd784fdce79d1f32aaf2d794835ada02932 | sha256sum -c -
tar --ignore-zeros -xzf apk-tools.apk sbin/apk.static
install -m 755 sbin/apk.static "$bin/apk"
"$bin/apk" --version
