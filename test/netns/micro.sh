#!/bin/sh
# Run inside the disposable native OpenWrt or Entware integration container.
set -eu
[ -f /.dockerenv ] && [ -x /binaries/keenproxy ] || exit 1
case "$1" in
    entware)
        . /work/topology.sh
        ipt=/opt/sbin/iptables
        ;;
    openwrt)
        grep -F "$KP_OPENWRT_VERSION" /etc/openwrt_release
        mkdir -p /var/lock /var/run
        opkg update
        opkg install ip-full iptables-nft iptables-mod-tproxy curl
        ipt=$(command -v iptables)
        "$ipt" --version | grep -F '(nf_tables)'
        for side in lan wan; do
            ip netns add "$side"
            ip link add "kp-$side" type veth peer name eth0 netns "$side"
            ip link set "kp-$side" up
            ip -n "$side" link set eth0 up
        done
        ip addr add 192.0.2.1/24 dev kp-lan
        ip addr add 198.51.100.1/24 dev kp-wan
        ip -n lan addr add 192.0.2.2/24 dev eth0
        ip -n wan addr add 198.51.100.2/24 dev eth0
        ip -n lan route add default via 192.0.2.1
        ip -n wan route add default via 198.51.100.1
        echo 1 >/proc/sys/net/ipv4/ip_forward
        ;;
    *) exit 2 ;;
esac
ip -n lan link set lo up
ip -n wan link set lo up
ip -n wan addr add 203.0.113.81/32 dev lo
ip route add unreachable 203.0.113.81/32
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
dns: {listen: '0.0.0.0:5354', upstreams: ['udp://198.51.100.2:53']}
intercept: {mode: tproxy}
geoip: {databases: [{id: dbip, enabled: false}]}
connections:
  - {id: proxy, type: link, link: 'vless://11111111-2222-3333-4444-555555555555@198.51.100.2:18081?type=tcp&security=none'}
groups:
  - {name: test, target: proxy, entries: ['203.0.113.81']}
networks:
  - {name: LAN, cidr: 192.0.2.0/24, mode: split}
YAML
ip netns exec wan /binaries/peer /tmp/micro/peer.json &
peer=$!
ip netns exec wan /binaries/probe serve &
server=$!
/binaries/keenproxy -config /tmp/micro/config.yaml -rule-sets /tmp/micro/rules -watch 1s \
    -iptables "$ipt" -iptables-restore "$ipt-restore" &
daemon=$!
trap 'kill "$daemon" "$peer" "$server" 2>/dev/null || :; wait' EXIT
ready() {
    curl -fsS --max-time 3 -H "Authorization: Bearer $(cat token)" http://127.0.0.1:8086/api/status | grep -Eq '"firewall"[[:space:]]*:[[:space:]]*true' &&
        "$ipt" -w -t mangle -C PREROUTING -j KEENPROXY_UDP && test -s /tmp/leaf.der
}
wait_ready() {
    for i in $(seq 1 30); do
        kill -0 "$daemon" "$peer" "$server"
        if ready; then return; fi
        sleep 1
    done
    exit 1
}
wait_ready
ip netns exec lan /binaries/probe
"$ipt" -w -t mangle -D PREROUTING -j KEENPROXY_UDP
wait_ready
ip netns exec lan /binaries/probe
"$ipt" -w -t nat -nvxL KEENPROXY_TCP | awk '$1+0>0 && $3=="REDIRECT" {hit=1} END {exit !hit}'
"$ipt" -w -t mangle -nvxL KEENPROXY_UDP | awk '$1+0>0 && $3=="TPROXY" {hit=1} END {exit !hit}'
echo 'PASS: micro VLESS, DNS, HTTP, HTTPS, TCP/UDP interception and firewall recovery'
