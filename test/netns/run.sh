#!/bin/sh
# Exercise the production VLESS policy in disposable network namespaces.
set -eu

fail() { echo "FAIL: $*" >&2; exit 1; }
[ -f /.dockerenv ] || fail "refusing to run outside the disposable container"
for tool in ip iptables curl python3; do command -v "$tool" >/dev/null || fail "missing $tool"; done

# LAN client -- router -- synthetic WAN. The WAN-only target has no direct
# route from the router, so a successful transfer must cross the VLESS peer.
for side in lan wan; do
    ip netns add "$side"
    ip link add "kp-$side" type veth peer name eth0 netns "$side"
    ip link set "kp-$side" up
    ip -n "$side" link set eth0 up
    ip -n "$side" link set lo up
done
ip addr add 192.0.2.1/24 dev kp-lan
ip addr add 198.51.100.1/24 dev kp-wan
ip -n lan addr add 192.0.2.2/24 dev eth0
ip -n wan addr add 198.51.100.2/24 dev eth0
ip -n lan route add default via 192.0.2.1
ip -n wan route add default via 198.51.100.1
ip -n wan addr add 203.0.113.81/32 dev lo
ip route add unreachable 203.0.113.81/32
echo 1 >/proc/sys/net/ipv4/ip_forward

umask 077
mkdir /tmp/micro
cd /tmp/micro
cat /proc/sys/kernel/random/uuid >token
cat >peer.json <<'JSON'
{"inbounds":[{"type":"vless","listen":"198.51.100.2","listen_port":18081,"users":[{"uuid":"11111111-2222-3333-4444-555555555555"}]}],"outbounds":[{"type":"direct"}]}
JSON
cat >config.yaml <<'YAML'
lan: {interface: kp-lan, wan: kp-wan}
api: {listen: '127.0.0.1:8086', token_file: /tmp/micro/token}
dns:
  listen: '0.0.0.0:5354'
  upstreams: ['udp://198.51.100.2:53']
  records:
    - {name: '*.home.test', ip: 192.0.2.40}
    - {name: printer.home.test, ip: 192.0.2.41}
intercept: {mode: tproxy}
geoip: {databases: [{id: dbip, enabled: false}]}
connections:
  - {id: proxy, type: link, link: 'vless://11111111-2222-3333-4444-555555555555@198.51.100.2:18081?type=tcp&security=none'}
groups:
  - {name: test, target: proxy, entries: ['echo.test', '203.0.113.81']}
networks:
  - {name: LAN, cidr: 192.0.2.0/24, mode: split}
YAML
ip netns exec wan /work/sbserver /tmp/micro/peer.json >/tmp/micro/peer.log 2>&1 &
peer=$!
ip netns exec wan /work/microprobe serve >/tmp/micro/probe.log 2>&1 &
server=$!
/work/axui -config /tmp/micro/config.yaml -rule-sets /tmp/micro/rules -watch 1s \
    -iptables /usr/sbin/iptables -iptables-restore /usr/sbin/iptables-restore >/tmp/micro/daemon.log 2>&1 &
daemon=$!
cleanup() {
    kill "$daemon" "$peer" "$server" 2>/dev/null || :
    wait 2>/dev/null || :
    ip netns del lan 2>/dev/null || :
    ip netns del wan 2>/dev/null || :
}
trap cleanup EXIT HUP INT TERM

api() {
    curl -fsS --max-time 5 -H "Authorization: Bearer $(cat token)" "http://127.0.0.1:8086/api/$1"
}
ready() {
    api status | python3 -c 'import json,sys; assert json.load(sys.stdin)["firewall"]' 2>/dev/null &&
        iptables -w -t mangle -C PREROUTING -j AXUI_UDP 2>/dev/null && test -s /tmp/leaf.der
}
wait_ready() {
    for i in $(seq 1 40); do
        kill -0 "$daemon" "$peer" "$server" 2>/dev/null || { cat /tmp/micro/daemon.log; fail "fixture process exited"; }
        if ready; then return; fi
        sleep 0.5
    done
    cat /tmp/micro/daemon.log
    fail "interception did not become ready"
}
wait_ready

# A matching mark on a router-originated socket must not route to the proxy.
ip -4 rule show | grep -Eq '10100:.*iif kp-lan([[:space:]]|$)' || fail "TPROXY policy missing LAN selector"
ip netns exec lan python3 - <<'PY'
import socket, struct
for name, expected in [('printer.home.test', '192.0.2.41'), ('other.home.test', '192.0.2.40')]:
    labels = b''.join(bytes([len(part)]) + part.encode() for part in name.split('.'))
    request = struct.pack('!HHHHHH', 42, 256, 1, 0, 0, 0) + labels + b'\0\0\1\0\1'
    with socket.socket(socket.AF_INET, socket.SOCK_DGRAM) as sock:
        sock.settimeout(3)
        sock.sendto(request, ('192.0.2.1', 53))
        answer = sock.recv(512)
        assert answer[:2] == request[:2] and answer[6:8] == b'\0\1' and answer[-4:] == socket.inet_aton(expected), answer
PY

# UDP/TCP DNS including NXDOMAIN, payload-verified HTTP/HTTPS and UDP echo.
ip netns exec lan /work/microprobe
# Domain sniffing selects the same group independently of its explicit IP row.
ip netns exec lan curl -fsS --max-time 15 http://echo.test:8080/ -o /tmp/micro/domain-page
[ "$(wc -c </tmp/micro/domain-page)" = 1048576 ] || fail "domain-routed response size"

# Authenticated whole-draft Apply, followed by another traffic check.
api config >/tmp/micro/apply.json
curl -fsS --max-time 15 -X PUT -H "Authorization: Bearer $(cat token)" \
    -H 'Content-Type: application/json' --data-binary @/tmp/micro/apply.json \
    http://127.0.0.1:8086/api/config >/dev/null || fail "authenticated Apply"
wait_ready
ip netns exec lan /work/microprobe

# Removing a jump simulates firmware interference; the watchdog must restore it.
iptables -w -t mangle -D PREROUTING -j AXUI_UDP
wait_ready
ip netns exec lan /work/microprobe
iptables -w -t nat -nvxL AXUI_TCP | awk '$1+0>0 && $3=="REDIRECT" {hit=1} END {exit !hit}' || fail "TCP REDIRECT counters"
iptables -w -t mangle -nvxL AXUI_UDP | awk '$1+0>0 && $3=="TPROXY" {hit=1} END {exit !hit}' || fail "UDP TPROXY counters"

echo 'PASS: Micro VLESS domain/IP routing, DNS, Apply, verified TCP/UDP traffic and firewall recovery'
# Direct local-address and interception-port traffic must be dropped without
# looping, while transit traffic to the same ports remains usable.
ip netns add listener-router
ip netns exec listener-router sh /work/test/netns/listener-loop.sh
ip netns del listener-router
