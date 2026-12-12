#!/usr/bin/env python3
"""Real 128 MiB micro gate for the KeenProxy Micro profile.

The measured daemon is the production micro binary built with MICRO_TAGS and
the embedded micro UI. It runs in a separate router container limited to
128 MiB with no swap; its entrypoint joins the holder's network namespace
before exec. This controller process runs the fixture, the sing-box peer,
the echo server, the TCP/UDP client generator, and the sampler in its own
cgroup, so only the daemon is charged to the router memory limit.

The gate runs the daemon WITHOUT GOMEMLIMIT/GOGC/GOMAXPROCS in the
environment, certifying the production defaults from runtime_micro.go. Each
RSS sample and the lifetime VmHWM must stay at or below 64 MiB; the router
container must not be OOMKilled (checked separately by the runner).

One run: 5 s idle, 30 s with 8 payload-verified TCP streams plus one UDP
echo flow, 20 s TCP drain, then 10 Apply cycles alternating the interception
TCP/UDP listener ports. Traffic loss, a missing sample, a missing VmHWM, or
an RSS/VmHWM above 64 MiB fails the run; nothing is skipped.
"""
import argparse
import json
import os
from pathlib import Path
import signal
import socket
import sys

import scenario
import stress
import protocol

STREAMS = protocol.STREAMS
IDLE_SECONDS = protocol.IDLE_SECONDS
LOAD_SECONDS = protocol.LOAD_SECONDS
DRAIN_SECONDS = protocol.DRAIN_SECONDS
APPLIES = protocol.APPLIES
SAMPLE_INTERVAL = protocol.SAMPLE_INTERVAL
TAG = protocol.TAG
# The daemon limit charged to the router cgroup; every sample and VmHWM must
# stay at or below this. 64 MiB = 64 * 1024 * 1024 bytes.
RSS_LIMIT_BYTES = 64 * 1024 * 1024
CONTROL = scenario.TARGETS[1]
MIN_BPS = 10_000_000

SETTINGS = {
    "streams": STREAMS,
    "protocol": "vless",
    "minimum_bps": MIN_BPS,
    "idle_seconds": IDLE_SECONDS,
    "load_seconds": LOAD_SECONDS,
    "drain_seconds": DRAIN_SECONDS,
    "applies": APPLIES,
    "sample_seconds": SAMPLE_INTERVAL,
    "rss_limit_bytes": RSS_LIMIT_BYTES,
    "daemon_env_overrides": "off",
}


class MicroError(scenario.ScenarioError):
    pass


def require_no_env_overrides(pid):
    """The measured daemon must run with the production defaults, no overrides."""
    blob = (Path("/proc") / str(pid) / "environ").read_bytes()
    values = stress.parse_environ(blob)
    for key in ("GOMEMLIMIT", "GOGC", "GOMAXPROCS"):
        if key in values:
            raise MicroError("measured daemon has " + key + "=" + repr(values[key]) + "; production defaults require it unset")
    return values


def check_sample(row, stage):
    """Apply the same limits to timed phases and asynchronous Apply samples."""
    if not row.get("hwm_bytes"):
        raise MicroError("missing daemon VmHWM at " + stage)
    if row["rss_bytes"] > RSS_LIMIT_BYTES:
        raise MicroError("daemon RSS " + str(row["rss_bytes"]) + " bytes exceeds the " + str(RSS_LIMIT_BYTES) + " byte limit at " + stage)
    if row["hwm_bytes"] > RSS_LIMIT_BYTES:
        raise MicroError("daemon VmHWM " + str(row["hwm_bytes"]) + " bytes exceeds the " + str(RSS_LIMIT_BYTES) + " byte limit at " + stage)


def new_result():
    return {"schema_version": 1, "success": False, "settings": dict(SETTINGS),
            "phases": {}, "samples": {}, "traffic": {}, "apply_count": 0,
            "applied_intercept_ports": []}


class MicroFixture(protocol.ProtocolFixture):
    """Run the same topology with production defaults and a reachable control."""

    check_environment = staticmethod(require_no_env_overrides)

    def install_routes(self):
        super().install_routes()
        self.ip(self.router, "route", "del", "unreachable", CONTROL + "/32")

    def configuration(self):
        config, server = super().configuration()
        del config["subscriptions"]
        config["connections"] = [{"id": TAG, "type": "link", "link": (
            f"vless://{protocol.VLESS_UUID}@{protocol.VLESS_HOST}:{scenario.VLESS_PORT}"
            "?type=tcp&security=none")}]
        return config, server


def control_echo():
    """Probe from the client namespace using fresh flows after each Apply."""
    replies = {}
    for name, kind in (("tcp", socket.SOCK_STREAM), ("udp", socket.SOCK_DGRAM)):
        payload = os.urandom(32)
        with socket.socket(socket.AF_INET, kind) as sock:
            sock.settimeout(3)
            try:
                sock.connect((CONTROL, scenario.PORT))
                sock.sendall(payload)
                reply = sock.recv(len(payload), socket.MSG_WAITALL if name == "tcp" else 0)
            except (TimeoutError, ConnectionResetError, ConnectionRefusedError, BrokenPipeError):
                reply = b""
            if reply and reply != payload:
                raise MicroError("corrupt control echo: " + name)
            replies[name] = bool(reply)
    print(json.dumps(replies))


def verify_routing(fixture, evidence):
    """Only direct traffic enters the WAN on eth0 addressed to the echo host."""
    def firewall(*args):
        return fixture.execute(fixture.wan, "iptables", *args)

    firewall("-N", "CONTROL")
    firewall("-I", "INPUT", "-i", "eth0", "-d", CONTROL, "-j", "CONTROL")
    for proto in ("tcp", "udp"):
        # Ignore late FIN/ACK packets from the preceding TCP probe.
        flags = ["--syn"] if proto == "tcp" else []
        firewall("-A", "CONTROL", "-p", proto, *flags, "--dport", str(scenario.PORT), "-j", "RETURN")
    for mode in ("direct", "disabled", "enabled"):
        config = fixture.api("config")
        group = config["groups"][0]
        group["entries"] = [CONTROL]
        group["target"] = "direct" if mode == "direct" else TAG
        config["connections"][0]["disabled"] = mode == "disabled"
        fixture.api("config", config)
        firewall("-Z", "CONTROL")
        replies = json.loads(fixture.execute(fixture.client, sys.executable, __file__, "_control"))
        counts = firewall("-nvxL", "CONTROL").splitlines()[2:]
        tcp, udp = (int(line.split()[0]) for line in counts)
        evidence[mode] = {"echo": replies, "direct_tcp_syn": tcp, "direct_udp": udp}
        fixture.healthy()
        if replies != {"tcp": mode != "disabled", "udp": mode != "disabled"}:
            raise MicroError("unexpected control echo: " + mode)
        if (tcp > 0, udp > 0) != (mode == "direct", mode == "direct"):
            raise MicroError("unexpected direct packets: " + mode)


def main():
    if sys.argv[1:2] == ["_control"]:
        return control_echo()
    parser = argparse.ArgumentParser(description=__doc__)
    parser.set_defaults(scenario="vless")
    parser.add_argument("--binary", required=True)
    parser.add_argument("--router-pid", type=int, required=True)
    parser.add_argument("--router-id", required=True)
    parser.add_argument("--server", required=True)
    parser.add_argument("--output", required=True)
    parser.add_argument("--handshake", required=True, help="shared router configuration directory")
    args = parser.parse_args()
    def interrupted(signum, frame):
        raise MicroError("micro gate interrupted by signal " + str(signum))
    signal.signal(signal.SIGTERM, interrupted)
    signal.signal(signal.SIGINT, interrupted)
    protocol.run(args, new_result(), MicroFixture, check_sample, verify_routing)
    return 0


if __name__ == "__main__":
    try:
        sys.exit(main())
    except Exception as exc:
        print("micro gate failed: " + str(exc), file=sys.stderr)
        sys.exit(1)
