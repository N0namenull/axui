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
import shutil
import signal
import subprocess
import sys
import time
import traceback
import uuid

import scenario
import stress
import protocol

STREAMS = protocol.STREAMS
MTU = protocol.MTU
IDLE_SECONDS = protocol.IDLE_SECONDS
LOAD_SECONDS = protocol.LOAD_SECONDS
DRAIN_SECONDS = protocol.DRAIN_SECONDS
APPLIES = protocol.APPLIES
READY_TIMEOUT = protocol.READY_TIMEOUT
DRAIN_WAIT = protocol.DRAIN_WAIT
SAMPLE_INTERVAL = protocol.SAMPLE_INTERVAL
INTERCEPT_PORT_BASE = protocol.INTERCEPT_PORT_BASE
TAG = protocol.TAG
# The daemon limit charged to the router cgroup; every sample and VmHWM must
# stay at or below this. 64 MiB = 64 * 1024 * 1024 bytes.
RSS_LIMIT_BYTES = 64 * 1024 * 1024

SETTINGS = {
    "streams": STREAMS,
    "mtu": MTU,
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


def require_memory_within_limit(pid, stage):
    """Every RSS sample and the lifetime VmHWM must stay at or below 64 MiB."""
    row = protocol.memory_sample(pid, stage)
    if row["rss_bytes"] > RSS_LIMIT_BYTES:
        raise MicroError("daemon RSS " + str(row["rss_bytes"]) + " bytes exceeds the " + str(RSS_LIMIT_BYTES) + " byte limit at " + stage)
    if row["hwm_bytes"] > RSS_LIMIT_BYTES:
        raise MicroError("daemon VmHWM " + str(row["hwm_bytes"]) + " bytes exceeds the " + str(RSS_LIMIT_BYTES) + " byte limit at " + stage)
    return row


def new_result():
    return {"schema_version": 1, "success": False, "settings": dict(SETTINGS),
            "phases": {}, "samples": {}, "traffic": {}, "apply_count": 0,
            "applied_intercept_ports": []}


def guarded(output, state, body):
    """Publish the result and always clean up, even when teardown fails too."""
    result = new_result()
    error = None
    try:
        body(result)
        result["success"] = True
    except BaseException as exc:
        error = exc
        result["error"] = str(exc)
        directory = state.get("directory")
        if directory is not None and Path(directory).exists():
            try:
                (Path(directory) / "failure.log").write_text(traceback.format_exc())
            except OSError:
                pass
    cleanup = state.get("cleanup")
    if cleanup is not None:
        try:
            cleanup.close()
        except Exception as exc:
            result.setdefault("cleanup_error", str(exc))
            error = error or exc
    try:
        scenario.save_json(output, result)
    except Exception as exc:
        result["result_error"] = str(exc)
        error = error or exc
    if error is not None:
        raise MicroError(str(error)) from error
    return result


class MicroFixture(scenario.Fixture):
    """Single-AWG micro fixture whose measured daemon lives in the router container.

    The daemon process is owned by the router container entrypoint; this
    controller samples its host PID through the shared host PID namespace.
    """

    def __init__(self, args, directory, handshake, cleanup):
        super().__init__(args, directory, cleanup)
        self.handshake = handshake
        self.daemon_pid = None
        self.holder_pid = None

    def setup(self):
        # Mirror ProtocolFixture: create the router, client, and wan netns with
        # veth links, addresses, and routes, then publish the fixture handshake
        # for the router entrypoint. Only the daemon runs inside the router ns.
        for name in (self.router, self.client, self.wan):
            self.cleanup.add(lambda name=name: self.remove_namespace(name))
            scenario.command(["ip", "netns", "add", name])
            self.ip(name, "link", "set", "lo", "up")
        for name, peer, address, remote in ((self.client, "lan0", "192.168.77.1/24", "192.168.77.10/24"),
                                            (self.wan, "wan0", "198.51.100.1/24", "198.51.100.2/24")):
            self.ip(self.router, "link", "add", peer, "type", "veth", "peer", "name", "eth0", "netns", name)
            self.ip(self.router, "addr", "add", address, "dev", peer)
            self.ip(self.router, "link", "set", peer, "up")
            self.ip(name, "addr", "add", remote, "dev", "eth0")
            self.ip(name, "link", "set", "eth0", "up")
        self.install_routes()
        self.execute(self.router, "sysctl", "-w", "net.ipv4.ip_forward=1")
        for target in scenario.TARGETS:
            self.ip(self.wan, "addr", "add", target + "/32", "dev", "lo")
        if not Path("/dev/net/tun").exists():
            Path("/dev/net").mkdir(parents=True, exist_ok=True)
            os.mknod("/dev/net/tun", 0o20666, os.makedev(10, 200))
        self.launch(self.wan, "echo", sys.executable, self.script, "_echo", self.directory / "server-active.json")
        config, server = self.configuration()
        # The router container is a separate mount namespace: it reads the config
        # and server from the shared results directory, so they live there.
        self.handshake.mkdir(parents=True, exist_ok=True)
        config_path, server_path = self.handshake / "config.yaml", self.handshake / "server.json"
        scenario.save_json(config_path, config)
        scenario.save_json(server_path, server)
        (self.handshake / "token").write_text(self.token + "\n")
        self.launch(self.wan, "sbserver", self.args.server, server_path)
        holder = subprocess.Popen(["ip", "netns", "exec", self.router, "sleep", "infinity"],
                                  stdout=subprocess.DEVNULL, stderr=subprocess.DEVNULL)
        self.cleanup.add(lambda: scenario.stop_process(holder))
        self.holder_pid = holder.pid
        scenario.save_json(self.handshake / "request.json",
                           {"namespace": self.router, "holder_pid": holder.pid})
        self.cleanup.add(lambda: (self.handshake / "request.json").unlink(missing_ok=True))
        self.daemon_pid = self.wait_daemon_pid()
        protocol.require_live(self.daemon_pid)
        require_no_env_overrides(self.daemon_pid)
        self.cleanup.add(lambda: protocol.stop_daemon(self.daemon_pid))

    def wait_daemon_pid(self, seconds=READY_TIMEOUT):
        started = time.monotonic()
        while time.monotonic() - started < seconds:
            try:
                value = json.loads((self.handshake / "daemon-pid.json").read_text())
                pid = int(value["pid"])
            except (FileNotFoundError, ValueError, KeyError):
                time.sleep(0.2)
                continue
            return pid
        raise MicroError("timed out waiting for the measured daemon host PID")

    def healthy(self):
        return protocol.require_live(self.daemon_pid)

    def api(self, path, value=None):
        return super().api(path, value)

    def configuration(self):
        connection = protocol.awg_connection()
        # The daemon runs inside the router container and reads the token from
        # the shared handshake directory; point token_file there so the API
        # auth matches the token the controller writes.
        config = {"schema_version": 1,
                  "api": {"listen": "127.0.0.1:8086", "token_file": str(self.handshake / "token")},
                  "lan": {"interface": "lan0", "wan": "wan0"},
                  "dns": {"listen": "0.0.0.0:5354", "upstreams": ["udp://198.51.100.2:53"],
                          "fallback": "198.51.100.2:53"},
                  "geoip": {"databases": [{"id": "dbip", "enabled": False}]},
                  "intercept": {"mode": "tproxy"},
                  "connections": [connection],
                  # Micro rejects any subscriptions entry; the failover prober
                  # is disabled in micro, so no feed is needed.
                  "groups": [{"name": "micro", "target": TAG, "entries": [scenario.TARGETS[0]]}],
                  "networks": [{"name": "Synthetic LAN", "cidr": "192.168.77.0/24", "mode": "split"}]}
        return config, protocol.server_configuration("amneziawg")


def run(args):
    output = Path(args.output).resolve()
    output.parent.mkdir(parents=True, exist_ok=True)
    cleanup = scenario.Cleanup()
    directory = Path("/tmp") / ("keenproxy-micro-" + uuid.uuid4().hex)
    handshake = Path(args.handshake).resolve()
    state = {"cleanup": cleanup, "directory": directory, "handshake": handshake}
    fixture = MicroFixture(args, directory, handshake, cleanup)
    state["fixture"] = fixture
    cleanup.add(lambda: shutil.rmtree(handshake) if handshake.exists() else None)

    def preserve():
        if directory.exists():
            shutil.copytree(directory, output.with_suffix(".artifacts"))
    cleanup.add(lambda: shutil.rmtree(directory) if directory.exists() else None)
    cleanup.add(preserve)

    def body(result):
        result["holder_pid"] = fixture.holder_pid
        directory.mkdir()
        fixture.setup()
        pid = fixture.daemon_pid
        result["daemon_pid"] = pid
        rows = result["samples"]

        def phase(name, seconds, observe):
            samples = rows.setdefault(name, [])
            started = time.monotonic()
            protocol.measure_phase(samples, seconds,
                                   lambda: require_memory_within_limit(pid, name), observe,
                                   stop_checks=(fixture.healthy,))
            metrics = protocol.phase_metrics(samples)
            metrics["elapsed_seconds"] = round(time.monotonic() - started, 3)
            result["phases"][name] = metrics

        phase("idle", IDLE_SECONDS, lambda: fixture.stats())
        traffic = launch_traffic(fixture)
        wait_ready(fixture, traffic)
        before = read_state(traffic[1])
        phase("loaded", LOAD_SECONDS,
              lambda: protocol.validate_load(read_state(traffic[1]), time.monotonic()))
        after = read_state(traffic[1])
        result["traffic"]["loaded_verified_bytes"] = after["tcp_bytes"] - before["tcp_bytes"]
        stop_traffic(fixture, traffic)
        wait_drained(fixture)
        phase("drained", DRAIN_SECONDS, lambda: require_server_drained(fixture))
        sampler = scenario.ProcSampler(protocol.DaemonView(pid), rows.setdefault("reapplied", []), cleanup)
        sampler.start()
        for cycle in range(APPLIES):
            config = fixture.api("config")
            tcp, udp = protocol.intercept_ports(cycle)
            config["intercept"]["tcp_port"] = tcp
            config["intercept"]["udp_port"] = udp
            scenario.save_json(directory / f"apply-{cycle + 1}.json", config)
            fixture.api("config", config)
            result["apply_count"] += 1
            result["applied_intercept_ports"].append([tcp, udp])
            wait_port(fixture, tcp)
        sampler.close()
        result["phases"]["reapplied"] = protocol.phase_metrics(rows["reapplied"])
        final = read_state(traffic[1])
        protocol.validate_final(final)
        result["traffic"]["tcp_bytes"] = final["tcp_bytes"]
        result["traffic"]["udp_bytes"] = final["udp_bytes"]
        protocol.require_live(pid)

    return guarded(output, state, body)


def launch_traffic(fixture):
    state_path = fixture.directory / "micro.json"
    stop_path = fixture.directory / "micro.stop"
    process = fixture.launch(fixture.client, "micro", sys.executable,
                             str(Path(__file__)), "_traffic", str(state_path), str(stop_path))
    return process, state_path, stop_path


def read_state(path):
    try:
        return json.loads(path.read_text())
    except FileNotFoundError:
        raise MicroError("traffic state was never published") from None


def wait_ready(fixture, traffic):
    def ready():
        fixture.healthy()
        if not traffic[1].exists():
            return False
        protocol.validate_load(read_state(traffic[1]), time.monotonic())
        return True
    scenario.wait_for(ready, READY_TIMEOUT, "8 verified TCP streams and a live UDP echo")


def stop_traffic(fixture, traffic):
    process, state_path, stop_path = traffic
    stress.stop_owned(process, stop_path)
    fixture.processes = [(label, item) for label, item in fixture.processes if item is not process]


def require_server_drained(fixture):
    server = json.loads((fixture.directory / "server-active.json").read_text())
    if server["tcp_connections"] != 0:
        raise MicroError("server still holds TCP sessions during drain")
    return True


def wait_drained(fixture):
    def drained():
        fixture.healthy()
        if read_state(fixture.directory / "micro.json")["connected"] != 0:
            return False
        require_server_drained(fixture)
        return True
    scenario.wait_for(drained, DRAIN_WAIT, "TCP closure at client and server")


def wait_port(fixture, tcp_port):
    def applied():
        fixture.healthy()
        output = fixture.execute(fixture.router, "iptables", "-t", "nat", "-S", "KEENPROXY_TCP")
        # The REDIRECT target emits --to-ports, not --dport.
        return f"--to-ports {tcp_port}" in output
    scenario.wait_for(applied, 15, "interception on the freshly applied TCP port " + str(tcp_port))


def main():
    if len(sys.argv) > 1 and sys.argv[1] == "_traffic":
        return protocol.protocol_traffic(sys.argv[2], sys.argv[3])
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--binary", required=True)
    parser.add_argument("--server", required=True)
    parser.add_argument("--output", required=True)
    parser.add_argument("--handshake", required=True,
                        help="shared results directory; the router container reads the config "
                             "from it and writes the daemon host PID back through it")
    args = parser.parse_args()
    def interrupted(signum, frame):
        raise MicroError("micro gate interrupted by signal " + str(signum))
    signal.signal(signal.SIGTERM, interrupted)
    signal.signal(signal.SIGINT, interrupted)
    run(args)
    return 0


if __name__ == "__main__":
    try:
        sys.exit(main())
    except Exception as exc:
        print("micro gate failed: " + str(exc), file=sys.stderr)
        sys.exit(1)
