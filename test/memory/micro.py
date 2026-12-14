#!/usr/bin/env python3
"""Real 128 MiB micro gate for the AxUI Micro profile.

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
import threading
import time

import scenario
import stress
import protocol

import geo_fixture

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
GEO_MODES = ("off", "site", "ip", "both")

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
    """Apply the same limits to each timed phase and Apply sample."""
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

    def __init__(self, args, directory, handshake, cleanup):
        super().__init__(args, directory, handshake, cleanup)
        # The pinned pre-Geo control predates the firewall chain rename.
        if args.geo_matrix and args.binary == "/binaries/control":
            self.chain_prefix = "KEENPROXY"
        self.geo_evidence = None
        self.cold_samples = []
        self._boot_errors = []
        self._boot_stop = threading.Event()
        self._boot_thread = None

    def setup(self):
        try:
            super().setup(before_start=self._start_boot_sampling if self.args.geo_matrix else None)
        finally:
            self._boot_stop.set()
            if self._boot_thread is not None:
                self._boot_thread.join()
        if self._boot_errors:
            raise MicroError("startup sampling failed: " + str(self._boot_errors[0]))

    def _start_boot_sampling(self):
        # The container PID exists before exec. Begin polling before publishing
        # the start request and never charge script/namespace setup to the daemon.
        pid = self.args.router_pid
        proc = Path("/proc") / str(pid)
        exe = proc / "exe"
        if pid <= 1 or self.args.router_id not in (proc / "cgroup").read_text():
            raise MicroError("startup PID is outside the router cgroup")

        def watch():
            try:
                while not self._boot_stop.is_set():
                    if exe.samefile(self.args.binary):
                        try:
                            self.cold_samples.append(protocol.memory_sample(pid, "cold"))
                        except scenario.ScenarioError:
                            # Immediately after exec, procfs can still report zero
                            # anonymous RSS. Once initialized, missing rows are fatal.
                            if self.cold_samples:
                                raise
                    self._boot_stop.wait(0.03)
            except Exception as exc:
                self._boot_errors.append(exc)

        self._boot_thread = threading.Thread(target=watch)
        self._boot_thread.start()

    def install_routes(self):
        super().install_routes()
        self.ip(self.router, "route", "del", "unreachable", CONTROL + "/32")

    def configuration(self):
        config, server = super().configuration()
        del config["subscriptions"]
        config["connections"] = [{"id": TAG, "type": "link", "link": (
            f"vless://{protocol.VLESS_UUID}@{protocol.VLESS_HOST}:{scenario.VLESS_PORT}"
            "?type=tcp&security=none")}]
        if self.args.geo_matrix and self.args.geo_mode != "off":
            self.handshake.mkdir(parents=True, exist_ok=True)
            config_path = str(self.handshake / "config.yaml")
            geo_config, self.geo_evidence = geo_fixture.prepare(
                self.args.binary, config_path, self.args.geo_mode, self.args.geo_size)
            geo_groups = geo_config.pop("groups")
            config.update(geo_config)
            config["groups"].extend(geo_groups)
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


def record_cgroup(fixture, result, phase):
    """Read the router-only lifetime peak directly from cgroup v2."""
    pid = fixture.daemon_pid
    membership = (Path("/proc") / str(pid) / "cgroup").read_text().splitlines()
    entry = next((line[3:] for line in membership if line.startswith("0::")), "")
    if not entry.startswith("/") or fixture.args.router_id not in entry:
        raise MicroError("requires the router cgroup v2 path in the host cgroup namespace")
    root = Path("/sys/fs/cgroup") / entry.lstrip("/")
    row = {name: int((root / filename).read_text()) for name, filename in (
        ("current_bytes", "memory.current"), ("peak_bytes", "memory.peak"),
    )}
    if not 0 < row["current_bytes"] <= row["peak_bytes"]:
        raise MicroError("missing or inconsistent router cgroup peak")
    result.setdefault("router_cgroup", {})[phase] = row


def summarize_geo_phase(fixture, result, phase, rows):
    for row in rows:
        check_sample(row, phase)
    result["samples"][phase] = rows
    result["phases"][phase] = protocol.phase_metrics(rows)
    record_cgroup(fixture, result, phase)


def observe_geo_phase(fixture, result, phase):
    if phase == "cold":
        summarize_geo_phase(fixture, result, phase, fixture.cold_samples)
        result["geo"] = fixture.geo_evidence or {"mode": "off", "size": fixture.args.geo_size}
    else:
        record_cgroup(fixture, result, phase)
    if fixture.geo_evidence is None:
        return
    if phase in ("cold", "reapplied"):
        geo_fixture.probe(fixture, fixture.geo_evidence, phase=phase)
    if phase != "reapplied":
        return
    for action in ("refresh", "unload"):
        started = time.monotonic()
        pid = fixture.daemon_pid
        rows = [protocol.memory_sample(pid, action)]
        sampler = scenario.ProcSampler(protocol.DaemonView(pid), rows, fixture.cleanup)
        sampler.start()
        try:
            if action == "unload":
                config = fixture.api("config")
                config.pop("micro_geo")
                config["groups"] = [g for g in config["groups"] if not g.get("geosite_tags") and not g.get("countries")]
                fixture.api("config", config)
                fixture.healthy()
            geo_fixture.probe(fixture, fixture.geo_evidence, phase=action)
        finally:
            sampler.close()
        rows.append(protocol.memory_sample(pid, action))
        summarize_geo_phase(fixture, result, action, rows)
        result["phases"][action]["elapsed_seconds"] = round(time.monotonic() - started, 3)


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
    parser.add_argument("--geo-mode", choices=GEO_MODES, default="off")
    parser.add_argument("--geo-size", choices=("small", "max"), default="small")
    parser.add_argument("--geo-matrix", action="store_true")
    args = parser.parse_args()
    def interrupted(signum, frame):
        raise MicroError("micro gate interrupted by signal " + str(signum))
    signal.signal(signal.SIGTERM, interrupted)
    signal.signal(signal.SIGINT, interrupted)
    protocol.run(args, new_result(), MicroFixture, check_sample, verify_routing,
                 observe_phase=observe_geo_phase if args.geo_matrix else None)
    return 0


if __name__ == "__main__":
    try:
        sys.exit(main())
    except Exception as exc:
        print("micro gate failed: " + str(exc), file=sys.stderr)
        sys.exit(1)
