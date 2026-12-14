#!/bin/sh
# OpenWrt procd service adapter for the disposable platform smoke container.
# This file is sourced by test/netns/micro.sh inside the pinned rootfs only.

service_prepare() {
    [ -x /binaries/keenproxy ] || { echo 'missing /binaries/keenproxy' >&2; return 1; }
    [ -r /platform-controller ] || { echo 'missing /platform-controller' >&2; return 1; }

    mkdir -p /usr/bin /etc/init.d /etc/keenproxy /var/run/ubus /var/run/keenproxy \
        /var/lib/keenproxy/rule-sets /usr/sbin
    cp /binaries/keenproxy /usr/bin/keenproxy
    cp /platform-controller /etc/init.d/keenproxy
    chmod 0755 /usr/bin/keenproxy /etc/init.d/keenproxy

    # procd's non-PID-1 mode joins an existing ubus bus. Start ubusd first;
    # procd then registers its service manager on that real bus.
    rm -f /var/run/ubus/ubus.sock
    ubusd -s /var/run/ubus/ubus.sock >/var/run/ubus/ubusd.log 2>&1 &
    _kp_ubusd_pid=$!
    if ! _kp_wait_for_ubus_socket; then
        service_cleanup
        return 1
    fi
    procd -s /var/run/ubus/ubus.sock >/var/run/ubus/procd.log 2>&1 &
    _kp_procd_pid=$!
    if ! _kp_wait_for_procd; then
        service_cleanup
        return 1
    fi
}

_kp_wait_for_ubus_socket() {
    _kp_left=10
    while [ "$_kp_left" -gt 0 ]; do
        if ubus -s /var/run/ubus/ubus.sock list >/dev/null 2>&1; then return 0; fi
        kill -0 "$_kp_ubusd_pid" 2>/dev/null || {
            cat /var/run/ubus/ubusd.log >&2
            echo 'ubusd exited before creating its socket' >&2
            return 1
        }
        sleep 1
        _kp_left=$((_kp_left - 1))
    done
    echo 'ubusd did not become ready' >&2
    cat /var/run/ubus/ubusd.log >&2
    return 1
}

_kp_wait_for_procd() {
    _kp_left=20
    while [ "$_kp_left" -gt 0 ]; do
        if ubus -s /var/run/ubus/ubus.sock call service list '{}' >/dev/null 2>&1; then return 0; fi
        kill -0 "$_kp_procd_pid" 2>/dev/null || {
            cat /var/run/ubus/procd.log >&2
            echo 'procd exited before registering the service manager' >&2
            return 1
        }
        sleep 1
        _kp_left=$((_kp_left - 1))
    done
    echo 'procd service manager did not become ready on ubus' >&2
    cat /var/run/ubus/procd.log >&2
    return 1
}

service_cmd() {
    case "${1:-}" in
        start|restart|stop) ;;
        *) echo 'Usage: service_cmd start|restart|stop' >&2; return 2 ;;
    esac
    /etc/init.d/keenproxy "$1"
}

service_cleanup() {
    # Parent must call service_cmd stop first, so this only tears down
    # ancillary infrastructure after the managed daemon has exited.
    if [ -n "${_kp_procd_pid:-}" ]; then
        kill -TERM "$_kp_procd_pid" 2>/dev/null || :
        wait "$_kp_procd_pid" 2>/dev/null || :
        unset _kp_procd_pid
    fi
    if [ -n "${_kp_ubusd_pid:-}" ]; then
        kill -TERM "$_kp_ubusd_pid" 2>/dev/null || :
        wait "$_kp_ubusd_pid" 2>/dev/null || :
        unset _kp_ubusd_pid
    fi
    rm -f /var/run/ubus/ubus.sock
}
