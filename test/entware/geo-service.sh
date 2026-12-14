#!/bin/sh
# Entware service adapter for the disposable platform smoke container.
# Sourced by test/netns/micro.sh after Entware has been provisioned.

service_prepare() {
    [ -x /opt/bin/sh ] || { echo 'missing /opt/bin/sh' >&2; return 1; }
    [ -x /binaries/keenproxy ] || { echo 'missing /binaries/keenproxy' >&2; return 1; }
    [ -r /platform-controller ] || { echo 'missing /platform-controller' >&2; return 1; }

    mkdir -p /opt/bin /opt/etc/init.d /opt/etc/keenproxy /opt/var/lib/keenproxy/rule-sets \
        /opt/var/run/keenproxy /var/run/keenproxy
    cp /binaries/keenproxy /opt/bin/keenproxy
    cp /platform-controller /opt/etc/init.d/S99keenproxy
    chmod 0755 /opt/bin/keenproxy /opt/etc/init.d/S99keenproxy
}

service_cmd() {
    case "${1:-}" in
        start|restart|stop) ;;
        *) echo 'Usage: service_cmd start|restart|stop' >&2; return 2 ;;
    esac
    /opt/bin/sh /opt/etc/init.d/S99keenproxy "$1"
}

service_cleanup() {
    # The caller stops KeenProxy before cleanup. Entware has no separate
    # service-manager daemon; rc.unslung dispatches init scripts on demand.
    :
}
