# Embedded in each package hook. Never source state as shell code.
set -eu
umask 077
fail() { echo "AxUI: $*" >&2; exit 1; }
case "${IPKG_INSTROOT:-}" in ''|/) ;; *) fail 'offline root installation is unsupported' ;; esac
if [ "$platform" = entware ]; then
    prefix=/opt
    bin=/opt/bin/axui
    init=/opt/etc/init.d/S99axui
    share=/opt/share/axui
else
    prefix=
    bin=/usr/bin/axui
    init=/etc/init.d/axui
    share=/usr/share/axui
fi
owner=$share/package-owner
config=$prefix/etc/axui/config.yaml
private=/usr/lib/axui
lock=$prefix/var/lock/axui-install.lock
exists() { [ -e "$1" ] || [ -L "$1" ]; }
linked() { [ -L "$1" ] && [ "$(readlink "$1")" = "$2" ]; }
owned() {
    [ -f "$owner" ] && [ "$(cat "$owner")" = "$manager" ] || return 1
    if [ "$manager" = apk ]; then
        linked "$owner" "$private/package-owner" && linked "$bin" "$private/axui" && linked "$init" "$private/init.d/axui"
    else
        [ ! -L "$owner" ] && [ ! -L "$bin" ] && [ ! -L "$init" ]
    fi
}
control() {
    if [ "$platform" = entware ]; then /bin/sh "$init" "$@"; else "$init" "$@"; fi
}
check_paths() {
    for path in "$bin" "$init" "$owner" "$config"; do
        parent=${path%/*}
        while [ -n "$parent" ]; do
            [ ! -L "$parent" ] || fail "linked destination: $parent"
            parent=${parent%/*}
        done
    done
    [ ! -L "$config" ] || fail 'linked configuration'
    if exists "$share/release"; then fail 'remove the bootstrap installation first'; fi
}
# opkg calls old prerm, new preinst, old postrm, new postinst on upgrades.
case "$action:${1:-}" in prerm:upgrade|postrm:upgrade) exit 0 ;; esac
case "$action" in
    preinst)
        check_paths
        mkdir -p "${lock%/*}"
        mkdir "$lock" || fail 'another installation is active'
        trap 'rm -f "$lock/state"; rmdir "$lock"' EXIT
        running=0
        enabled=0
        if [ "${1:-}" = upgrade ] || [ "${PKG_UPGRADE:-}" = 1 ]; then
            owned || fail 'foreign installation'
            if [ "$platform" = entware ]; then
                if [ -x "$init" ]; then enabled=1; fi
            elif control enabled; then enabled=1; fi
            if control status >/dev/null 2>&1; then running=1; control stop; fi
        else
            for path in "$owner" "$bin" "$init"; do
                if exists "$path"; then fail 'remove the standalone installation first'; fi
            done
        fi
        if pidof axui >/dev/null 2>&1; then fail 'another AxUI process is running'; fi
        printf '%s %s %s\n' "$manager" "$running" "$enabled" > "$lock/state"
        trap - EXIT
        ;;
    postinst)
        [ ! -L "$lock" ] && [ -f "$lock/state" ] || fail 'missing pre-install transaction'
        read -r transaction running enabled < "$lock/state"
        [ "$transaction" = "$manager" ] || fail 'wrong transaction owner'
        trap 'rm -f "$lock/state"; rmdir "$lock"' EXIT
        check_paths
        if [ "$manager" = apk ] && ! owned; then
            # apk can unpack after pre-install failure. Claim only vacant names.
            for path in "$owner" "$bin" "$init"; do
                if exists "$path"; then fail 'activation path already occupied'; fi
            done
            mkdir -p "$share" /usr/bin /etc/init.d
            ln -s "$private/package-owner" "$owner"
            ln -s "$private/axui" "$bin"
            ln -s "$private/init.d/axui" "$init"
        fi
        owned || fail 'invalid package ownership'
        mkdir -p "${config%/*}"
        if ! exists "$config"; then
            (
                set -C
                {
                    echo 'schema_version: 1'
                    if [ "$platform" = openwrt ]; then
                        printf 'api:\n  token_file: /etc/axui/token\nlan:\n  interface: br-lan\n'
                    fi
                    printf 'geoip:\n  databases:\n    - {id: dbip, enabled: false}\n'
                } > "$config"
            )
        fi
        if [ "$platform" = entware ]; then
            if [ "$enabled" = 1 ]; then chmod 755 "$init"; else chmod 644 "$init"; fi
        elif [ "$enabled" = 1 ]; then control enable; else control disable; fi
        "$bin" -dry-run -config "$config" >/dev/null 2>&1 || fail 'invalid settings; restore compatible configuration before starting'
        rm -f "$lock/state"
        rmdir "$lock"
        trap - EXIT
        if [ "$running" = 1 ]; then control start; fi
        ;;
    prerm)
        if ! owned; then
            # A rejected APK may be registered without activation links.
            [ "$manager" = apk ] && exit 0
            fail 'foreign installation'
        fi
        if control status >/dev/null 2>&1; then control stop; fi
        if pidof axui >/dev/null 2>&1; then fail 'service is still running'; fi
        if [ "$platform" = openwrt ]; then control disable; fi
        if [ "$manager" = apk ]; then rm -f "$bin" "$init" "$owner"; fi
        ;;
    postrm) : ;;
esac
