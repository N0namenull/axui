#!/usr/bin/env python3
"""Protocol runtime comparison for the micro 128 MiB program.

One lite daemon binary is measured twice: once carrying a single synthetic
AmneziaWG tunnel (MTU 1280) and once a single local VLESS-TCP tunnel without
TLS. The measured daemon runs in a separate router container limited to
128 MiB with no swap; its entrypoint joins the holder's network namespace
before exec. This controller process runs the fixture, the sing-box peer,
the echo server, the TCP/UDP client generator, and the sampler in its own
cgroup, so only the daemon is charged to the router memory limit.

Each run: 5 s idle, 30 s with 8 payload-verified TCP streams plus one UDP
echo flow, 20 s TCP drain, then 10 Apply cycles alternating the interception
TCP/UDP listener ports without changing the server. Traffic loss, a missing
sample, or a missing VmHWM fails the run; nothing is skipped. The runner
checks the router container's OOMKilled state separately.
"""
import argparse
import json
import base64
import os
from pathlib import Path
import select
import shutil
import signal
import socket
import subprocess
import sys
import threading
import time
import traceback
import uuid

import scenario
import stress

STREAMS = 8
MTU = 1280
IDLE_SECONDS = 5
LOAD_SECONDS = 30
DRAIN_SECONDS = 20
APPLIES = 10
READY_TIMEOUT = 20
DRAIN_WAIT = 20
UDP_FRESH_SECONDS = 2.0
SAMPLE_INTERVAL = 0.2
INTERCEPT_PORT_BASE = 17901
API = "http://127.0.0.1:8086"
VLESS_UUID = "11111111-2222-3333-4444-555555555555"
VLESS_HOST = "198.51.100.2"
TAG = "cmp1"
FEED = "protocol-comparison"
DAEMON_ENV = {"GOMAXPROCS": "2", "GOGC": "20", "GOMEMLIMIT": "48MiB"}

SETTINGS = {
    "streams": STREAMS,
    "mtu": MTU,
    "idle_seconds": IDLE_SECONDS,
    "load_seconds": LOAD_SECONDS,
    "drain_seconds": DRAIN_SECONDS,
    "applies": APPLIES,
    "sample_seconds": SAMPLE_INTERVAL,
    "daemon_gomaxprocs": DAEMON_ENV["GOMAXPROCS"],
    "daemon_gogc": DAEMON_ENV["GOGC"],
    "daemon_gomemlimit": DAEMON_ENV["GOMEMLIMIT"],
    "vless_tls": False,
    "awg_endpoint": "198.51.100.2",
}


class ProtocolError(scenario.ScenarioError):
    pass


class StreamStalled(ProtocolError):
    """A stream stopped progressing; the phase still records its last sample."""


class DaemonView:
    """Liveness/procfs view of the daemon owned by the router container.

    The controller cannot wait() on a foreign process, so liveness is probed
    with signal 0 and every sample reads the shared host PID namespace.
    """

    def __init__(self, pid, check=None):
        self.pid = pid
        self.check = check or (lambda pid: os.kill(pid, 0))

    def poll(self):
        try:
            self.check(self.pid)
        except ProcessLookupError:
            return 0
        except PermissionError:
            return None
        return None


def require_daemon_env(pid, expected=DAEMON_ENV):
    """The measured daemon must run with exactly the comparison runtime env."""
    blob = (Path("/proc") / str(pid) / "environ").read_bytes()
    values = stress.parse_environ(blob)
    for key, value in expected.items():
        if values.get(key) != value:
            raise ProtocolError("measured daemon " + key + " is " + repr(values.get(key)) + ", want " + value)
    return values


def require_live(pid):
    if DaemonView(pid).poll() is not None:
        raise ProtocolError("measured daemon exited (pid " + str(pid) + ")")
    return True


def stop_daemon(pid, timeout=10):
    """Terminate the measured daemon and wait for it to exit.

    The daemon is a foreign process owned by the router container, so the
    controller cannot wait() on it; liveness is probed with signal 0. This is
    best-effort: a daemon that already exited or cannot be signalled is not an
    error, because the router container teardown reaps it anyway.
    """
    view = DaemonView(pid)
    try:
        os.kill(pid, signal.SIGTERM)
    except (ProcessLookupError, PermissionError):
        return
    end = time.monotonic() + timeout
    while time.monotonic() < end and view.poll() is None:
        time.sleep(0.1)
    if view.poll() is None:
        try:
            os.kill(pid, signal.SIGKILL)
        except (ProcessLookupError, PermissionError):
            pass


def memory_sample(pid, stage):
    text = Path(f"/proc/{pid}/status").read_text()
    row = stress.read_memory(text)
    row["stage"] = stage
    row["time"] = time.monotonic()
    return row


def measure_phase(rows, seconds, read_sample, observe, stop_checks=()):
    """One timed phase on the shared 0.2 s cadence; the terminal sample counts."""
    started = time.monotonic()
    while True:
        try:
            for check in stop_checks:
                check()
            observe()
        except StreamStalled:
            raise
        rows.append(read_sample())
        remaining = seconds - (time.monotonic() - started)
        if remaining <= 0:
            break
        time.sleep(min(SAMPLE_INTERVAL, remaining))


def phase_metrics(rows):
    """Shared phase metrics plus the lifetime kernel high-water mark."""
    metrics = scenario.phase_metrics(rows)
    metrics["samples"] = len(rows)
    metrics["vmhwm_bytes"] = max(row["hwm_bytes"] for row in rows)
    return metrics


def new_result(protocol, run):
    return {"schema_version": 1, "protocol": protocol, "run": run, "success": False,
            "settings": dict(SETTINGS), "daemon_env": dict(DAEMON_ENV),
            "phases": {}, "samples": {}, "traffic": {}, "apply_count": 0,
            "applied_intercept_ports": []}


def guarded(result, output, state, body):
    """Publish the result and always clean up, even when teardown fails too."""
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
            result["success"] = False
            error = error or exc
    try:
        scenario.save_json(output, result)
    except Exception as exc:
        result["result_error"] = str(exc)
        error = error or exc
    if error is not None:
        raise ProtocolError(str(error)) from error
    return result


def validate_load(state, now):
    """8 live verified TCP streams and a fresh UDP echo, checked once."""
    if state.get("errors"):
        raise ProtocolError("traffic failure: " + repr(state["errors"]))
    if state.get("streams") != STREAMS or state.get("live") != STREAMS:
        raise ProtocolError("lost verified TCP streams during load")
    last = state.get("last")
    if type(last) is not list or len(last) != STREAMS:
        raise ProtocolError("missing per-stream progress")
    for index, stamp in enumerate(last):
        if type(stamp) not in (int, float) or not 0 <= now - stamp <= stress.FRESH_SECONDS:
            raise ProtocolError("TCP stream " + str(index) + " stopped progressing")
    udp_last = state.get("udp_last_success", 0)
    if type(udp_last) not in (int, float) or not 0 <= now - udp_last <= UDP_FRESH_SECONDS:
        raise ProtocolError("stale UDP echo")
    if type(state.get("udp_bytes")) is not int or state["udp_bytes"] <= 0:
        raise ProtocolError("UDP payload was never verified")
    return True


def validate_final(state):
    if state.get("errors"):
        raise ProtocolError("traffic failure: " + repr(state["errors"]))
    if state.get("connected") != 0:
        raise ProtocolError("TCP sessions did not close")
    if type(state.get("tcp_bytes")) is not int or state["tcp_bytes"] <= 0:
        raise ProtocolError("no verified TCP payload")
    if type(state.get("udp_bytes")) is not int or state["udp_bytes"] <= 0:
        raise ProtocolError("no verified UDP payload")
    return True


def tcp_stream(index, stop, stop_path, target, publish_stream):
    """One non-blocking echo stream verified byte-for-byte against its page.

    The stream keeps sending the page and verifying the echo for the whole
    run so a loaded phase always has fresh progress; a single one-shot page
    would idle and be closed by the echo server mid-load.
    """
    page = stress.build_page(index, 16384)
    verified = 0
    try:
        with socket.create_connection((target, scenario.PORT), timeout=8) as sock:
            sock.setblocking(False)
            sock.setsockopt(socket.IPPROTO_TCP, socket.TCP_NODELAY, 1)
            pending = page
            while not stop.is_set() and not Path(stop_path).exists() \
                    and not Path(stop_path).with_suffix(".tcp-stop").exists():
                now = time.monotonic()
                readable, writable, exceptional = select.select(
                    [sock], [sock] if pending else [], [sock], 0.1)
                if exceptional:
                    raise ProtocolError("socket exception on stream " + str(index))
                for ready in readable:
                    chunk = ready.recv(65536)
                    if not chunk:
                        raise ProtocolError("echo closed on stream " + str(index))
                    verified += stress.verify_span(page, verified, chunk)
                    publish_stream(index, verified, now)
                for ready in writable:
                    try:
                        sent = ready.send(pending)
                    except BlockingIOError:
                        continue
                    pending = pending[sent:]
                    if not pending:
                        # The page was fully handed to the socket; queue the
                        # next one so the stream keeps generating traffic.
                        pending = page
    except Exception as exc:
        raise ProtocolError("TCP stream " + str(index) + " failed: " + str(exc)) from exc


def protocol_traffic(state_path, stop_path):
    """8 TCP echo streams plus one UDP echo flow, published every 0.1 s."""
    state = {"streams": STREAMS, "live": 0, "last": [0.0] * STREAMS, "verified": [0] * STREAMS,
             "tcp_bytes": 0, "udp_bytes": 0, "udp_last_success": 0.0, "connected": 0,
             "errors": [], "seq": 0, "published_at": 0.0}
    lock, stop = threading.Lock(), threading.Event()
    signal.signal(signal.SIGTERM, lambda *_: stop.set())
    signal.signal(signal.SIGINT, lambda *_: stop.set())

    def publish_stream(index, verified, now):
        with lock:
            if state["last"][index] == 0.0:
                state["live"] += 1
                state["connected"] += 1
            delta = verified - state["verified"][index]
            state["last"][index] = now
            state["verified"][index] = verified
            if delta > 0:
                state["tcp_bytes"] += delta

    def publish():
        with lock:
            state["seq"] += 1
            state["published_at"] = time.monotonic()
            scenario.save_json(state_path, state)

    def udp():
        payload = b"protocol-udp-echo" * 64
        try:
            with socket.socket(socket.AF_INET, socket.SOCK_DGRAM) as sock:
                sock.settimeout(4)
                sock.connect((scenario.TARGETS[0], scenario.PORT))
                while not stop.is_set() and not Path(stop_path).exists():
                    sock.send(payload)
                    if sock.recv(65536) != payload:
                        raise ProtocolError("UDP echo payload mismatch")
                    with lock:
                        state["udp_bytes"] += len(payload)
                        state["udp_last_success"] = time.monotonic()
                    stop.wait(0.1)
        except Exception as exc:
            with lock:
                state["errors"].append("udp: " + str(exc))
            stop.set()

    def tcp(index):
        connected = False
        try:
            tcp_stream(index, stop, stop_path, scenario.TARGETS[0], publish_stream)
            connected = True
        except ProtocolError as exc:
            with lock:
                state["errors"].append(str(exc))
            stop.set()
        finally:
            if connected:
                with lock:
                    state["connected"] -= 1

    threads = [threading.Thread(target=tcp, args=(index,), daemon=True) for index in range(STREAMS)]
    udp_thread = threading.Thread(target=udp, daemon=True)
    try:
        for thread in threads:
            thread.start()
        udp_thread.start()
        while not stop.is_set() and not Path(stop_path).exists():
            publish()
            stop.wait(0.1)
        publish()
    finally:
        stop.set()
        for thread in [*threads, udp_thread]:
            thread.join(timeout=10)
        if any(thread.is_alive() for thread in [*threads, udp_thread]):
            state["errors"].append("traffic thread failed to stop")
        publish()
    return 1 if state["errors"] else 0


def awg_profile(private, server_public, index=1, mtu=MTU):
    """One synthetic AWG client profile with non-default header values."""
    return ("[Interface]\nPrivateKey = " + private + "\nAddress = 10.71." + str(index) + ".2/30\nMTU = " + str(mtu) + "\n"
            "Jc = 1\nJmin = 16\nJmax = 32\nS1 = 8\nS2 = 8\nH1 = 101\nH2 = 102\nH3 = 103\nH4 = 104\n"
            "[Peer]\nPublicKey = " + server_public + "\nEndpoint = 198.51.100.2:51821\nAllowedIPs = 0.0.0.0/0\n")


def server_configuration(protocol):
    """sing-box peer for the WAN namespace: the VLESS server or the AWG
    endpoint the measured daemon dials.

    The standalone echo server (scenario.echo_server) already owns the raw
    TCP/UDP echo on TARGETS:PORT, so this peer must not bind an echo inbound on
    the same address and port; doing so collides with the standalone listener.
    The peer is on the WAN link, not behind the unreachable echo routes.
    """
    server = {"log": {"level": "warn"},
              "outbounds": [{"type": "direct", "tag": "direct"}],
              "route": {"final": "direct"}}
    if protocol == "vless":
        # Plain TCP VLESS without TLS keeps the comparison off the external network.
        server["inbounds"] = [{"type": "vless", "tag": "vless-server",
                               "listen": VLESS_HOST, "listen_port": scenario.VLESS_PORT,
                               "users": [{"uuid": VLESS_UUID}]}]
    elif protocol == "amneziawg":
        server["endpoints"] = [awg_endpoint()]
    return server


def awg_keys():
    """Deterministic synthetic key pair shared by the profile and the endpoint.

    Mirrors scenario.configuration: the client private key is the base64 of a
    constant byte and the server private key of a shifted constant; both public
    keys are derived with wireguard-tools inside the fixture container, so the
    profile and the WAN endpoint always agree.
    """
    client_private = base64.b64encode(bytes([1]) * 32).decode()
    server_private = base64.b64encode(bytes([11]) * 32).decode()
    client_public = scenario.command(["wg", "pubkey"], input=client_private + "\n").strip()
    server_public = scenario.command(["wg", "pubkey"], input=server_private + "\n").strip()
    return client_private, server_private, client_public, server_public


def awg_endpoint(index=1):
    """The WAN-side WireGuard endpoint the measured daemon tunnels to.

    The header values mirror awg_profile so both ends of the tunnel agree on
    the AmneziaWG parameters; a mismatch would drop the handshake.
    """
    _, server_private, client_public, _ = awg_keys()
    return {"type": "wireguard", "tag": TAG, "system": True, "name": "cmpwg" + str(index),
            "address": ["10.71." + str(index) + ".1/30"], "private_key": server_private,
            "listen_port": 51820 + index, "mtu": MTU,
            "jc": 1, "jmin": 16, "jmax": 32, "s1": 8, "s2": 8, "h1": 101, "h2": 102, "h3": 103, "h4": 104,
            "peers": [{"public_key": client_public,
                       "allowed_ips": ["10.71." + str(index) + ".2/32"]}]}


def awg_connection():
    """The measured daemon's AWG client profile with the server public key."""
    client_private, _, _, server_public = awg_keys()
    return {"id": TAG, "type": "amneziawg", "amneziawg": awg_profile(client_private, server_public)}


def vless_connection(server=None, port=None):
    return {"id": TAG, "type": "singbox",
            "outbound": {"type": "vless", "server": server or VLESS_HOST,
                         "server_port": port or scenario.VLESS_PORT, "uuid": VLESS_UUID}}


def intercept_ports(cycle):
    """Interception ports for one Apply cycle: TCP and UDP alternate together."""
    tcp = INTERCEPT_PORT_BASE + 2 * cycle
    return tcp, tcp + 1


class ProtocolFixture(scenario.Fixture):
    """Single-protocol fixture whose measured daemon lives in the router container.

    The daemon process is owned by the router container entrypoint; this
    process verifies its environment and samples it through the shared host
    PID namespace at fixture.daemon_pid. The peer and the measured daemon
    share this container's network namespaces, so the daemon dials the peer
    and LAN clients reach it exactly as in the single-container scenario.
    """

    def __init__(self, args, directory, handshake, cleanup):
        super().__init__(args, directory, cleanup)
        self.protocol = args.scenario
        self.holder_pid = None
        self.daemon_pid = None
        # The daemon is container-owned; procfs sampling targets daemon_pid.
        self.daemon = None
        # Shared results directory; the router container reads the config and
        # server from it and writes the daemon host PID back through it.
        self.handshake = handshake

    def setup(self, before_start=None):
        # The router container nsenters into the netns this fixture creates;
        # publish its name and config path through the shared /results mount so
        # the entrypoint can find them, then wait for the daemon's host PID.
        for name in (self.router, self.client, self.wan):
            scenario.command(["ip", "netns", "add", name])
            self.cleanup.add(lambda name=name: self.remove_namespace(name))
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
        if self.protocol == "amneziawg" and not Path("/dev/net/tun").exists():
            Path("/dev/net").mkdir(parents=True, exist_ok=True)
            os.mknod("/dev/net/tun", 0o20666, os.makedev(10, 200))
        self.launch(self.wan, "echo", sys.executable, self.script, "_echo", self.directory / "server-active.json")
        config, server = self.configuration()
        # The router container is a separate mount namespace: it reads the config
        # and server from the shared results directory, so they live there, not
        # under the container-local /tmp working directory.
        self.handshake.mkdir(parents=True, exist_ok=True)
        config_path, server_path = self.handshake / "config.yaml", self.handshake / "server.json"
        # JSON is a YAML subset, accepted by the normal daemon loader.
        scenario.save_json(config_path, config)
        scenario.save_json(server_path, server)
        (self.handshake / "token").write_text(self.token + "\n")
        self.launch(self.wan, "sbserver", self.args.server, server_path)
        # The router container nsenters into the holder's network namespace, so a
        # long-lived holder process must live inside this fixture netns. Its host
        # PID is published through the handshake for the router entrypoint.
        holder = subprocess.Popen(["ip", "netns", "exec", self.router, "sleep", "infinity"],
                                  stdout=subprocess.DEVNULL, stderr=subprocess.DEVNULL)
        self.cleanup.add(lambda: scenario.stop_process(holder))
        self.holder_pid = holder.pid
        # Publish the holder and namespace through the shared handshake so the
        # router entrypoint can nsenter into the fixture netns and start the
        # measured daemon, then write the daemon host PID back.
        if before_start is not None:
            before_start()
        scenario.save_json(self.handshake / "request.json",
                           {"namespace": self.router, "holder_pid": holder.pid})
        self.cleanup.add(lambda: (self.handshake / "request.json").unlink(missing_ok=True))
        self.daemon_pid = self.wait_daemon_pid()
        self.cleanup.add(lambda: stop_daemon(self.daemon_pid))
        require_live(self.daemon_pid)
        self.check_environment(self.daemon_pid)
        scenario.wait_for(self.ready, READY_TIMEOUT, "daemon API and interception rules")

    check_environment = staticmethod(require_daemon_env)

    def wait_daemon_pid(self, seconds=READY_TIMEOUT):
        """Docker's init PID survives both execs. Never sample the shell or holder."""
        pid = self.args.router_pid
        proc = Path("/proc") / str(pid)
        if pid <= 1 or not self.args.router_id or self.args.router_id not in (proc / "cgroup").read_text():
            raise ProtocolError("measured PID does not belong to the router cgroup")
        deadline = time.monotonic() + seconds
        while time.monotonic() < deadline:
            if (proc / "exe").samefile(self.args.binary):
                return pid
            time.sleep(0.1)
        raise ProtocolError("router did not exec the measured binary")

    def healthy(self):
        super().healthy()
        return require_live(self.daemon_pid)

    def configuration(self):
        connection = awg_connection() if self.protocol == "amneziawg" \
            else vless_connection()
        config = {"schema_version": 1,
                  "api": {"listen": "127.0.0.1:8086", "token_file": str(self.handshake / "token")},
                  "lan": {"interface": "lan0", "wan": "wan0"},
                  "dns": {"listen": "0.0.0.0:5354", "upstreams": ["udp://198.51.100.2:53"],
                          "fallback": "198.51.100.2:53"},
                  "geoip": {"databases": [{"id": "dbip", "enabled": False}]},
                  "intercept": {"mode": "tproxy"},
                  "connections": [connection],
                  # A disabled feed keeps the failover prober from dialing the
                  # unreachable default URL every 15 s during the comparison.
                  "subscriptions": [{"id": FEED, "url": "https://example.invalid/feed", "disabled": True}],
                  "groups": [{"name": "cmp", "target": TAG, "entries": [scenario.TARGETS[0]]}],
                  "networks": [{"name": "Synthetic LAN", "cidr": "192.168.77.0/24", "mode": "split"}]}
        return config, server_configuration(self.protocol)


def run(args, result, fixture_type=ProtocolFixture, check_sample=None, verify_routing=None, observe_phase=None):
    """Keep the load and Apply sequence identical for comparison and certification."""
    output = Path(args.output).resolve()
    output.parent.mkdir(parents=True, exist_ok=True)
    cleanup = scenario.Cleanup()
    directory = Path("/tmp") / ("axui-protocol-" + uuid.uuid4().hex)
    # The router reads configuration through a shared mount, not the controller's /tmp.
    handshake = Path(args.handshake).resolve()
    state = {"cleanup": cleanup, "directory": directory, "handshake": handshake}
    fixture = fixture_type(args, directory, handshake, cleanup)
    cleanup.add(lambda: shutil.rmtree(handshake) if handshake.exists() else None)

    def preserve():
        if directory.exists():
            shutil.copytree(directory, output.with_suffix(".artifacts"))
            if (handshake / "daemon.log").exists():
                shutil.copyfile(handshake / "daemon.log", output.with_suffix(".artifacts") / "daemon.log")
    cleanup.add(lambda: shutil.rmtree(directory) if directory.exists() else None)
    cleanup.add(preserve)

    def body(result):
        directory.mkdir()
        fixture.setup()
        result["holder_pid"] = fixture.holder_pid
        pid = fixture.daemon_pid
        result["daemon_pid"] = pid
        rows = result["samples"]
        if observe_phase:
            observe_phase(fixture, result, "cold")

        def summarize(name):
            samples = rows[name]
            if check_sample:
                for row in samples:
                    check_sample(row, name)
            result["phases"][name] = phase_metrics(samples)

        def phase(name, seconds, observe):
            samples = rows.setdefault(name, [])
            started = time.monotonic()
            measure_phase(samples, seconds,
                          lambda: memory_sample(pid, name), observe,
                          stop_checks=(fixture.healthy,))
            summarize(name)
            result["phases"][name]["elapsed_seconds"] = round(time.monotonic() - started, 3)
            if observe_phase:
                observe_phase(fixture, result, name)

        phase("idle", IDLE_SECONDS, lambda: fixture.stats())
        traffic = launch_traffic(fixture)
        wait_ready(fixture, traffic)
        before = read_state(traffic[1])
        started = time.monotonic()
        phase("loaded", LOAD_SECONDS,
              lambda: validate_load(read_state(traffic[1]), time.monotonic()))
        after = read_state(traffic[1])
        result["traffic"]["loaded_verified_bytes"] = after["tcp_bytes"] - before["tcp_bytes"]
        bps = int(result["traffic"]["loaded_verified_bytes"] * 8 / (time.monotonic() - started))
        result["traffic"]["verified_bps"] = bps
        if bps < result["settings"].get("minimum_bps", 0):
            raise ProtocolError(f"verified throughput {bps} bps below required minimum")
        stop_traffic(fixture, traffic)
        wait_drained(fixture)
        phase("drained", DRAIN_SECONDS, lambda: require_server_drained(fixture))
        sampler = scenario.ProcSampler(DaemonView(pid), rows.setdefault("reapplied", []), cleanup)
        sampler.start()
        for cycle in range(APPLIES):
            config = fixture.api("config")
            tcp, udp = intercept_ports(cycle)
            config["intercept"]["tcp_port"] = tcp
            config["intercept"]["udp_port"] = udp
            scenario.save_json(directory / f"apply-{cycle + 1}.json", config)
            fixture.api("config", config)
            result["apply_count"] += 1
            result["applied_intercept_ports"].append([tcp, udp])
            wait_port(fixture, tcp)
        if verify_routing:
            result["routing"] = {}
            verify_routing(fixture, result["routing"])
        sampler.close()
        rows["reapplied"].append(memory_sample(pid, "reapplied"))
        summarize("reapplied")
        if observe_phase:
            observe_phase(fixture, result, "reapplied")
        final = read_state(traffic[1])
        validate_final(final)
        result["traffic"]["tcp_bytes"] = final["tcp_bytes"]
        result["traffic"]["udp_bytes"] = final["udp_bytes"]
        require_live(pid)

    return guarded(result, output, state, body)


def launch_traffic(fixture):
    state_path = fixture.directory / "protocol.json"
    stop_path = fixture.directory / "protocol.stop"
    process = fixture.launch(fixture.client, "protocol", sys.executable,
                             str(Path(__file__)), "_traffic", str(state_path), str(stop_path))
    return process, state_path, stop_path


def read_state(path):
    try:
        return json.loads(path.read_text())
    except FileNotFoundError:
        raise ProtocolError("traffic state was never published") from None


def wait_ready(fixture, traffic):
    def ready():
        fixture.healthy()
        if not traffic[1].exists():
            return False
        validate_load(read_state(traffic[1]), time.monotonic())
        return True
    scenario.wait_for(ready, READY_TIMEOUT, "8 verified TCP streams and a live UDP echo")


def stop_traffic(fixture, traffic):
    process, state_path, stop_path = traffic
    stress.stop_owned(process, stop_path)
    fixture.processes = [(label, item) for label, item in fixture.processes if item is not process]


def require_server_drained(fixture):
    server = json.loads((fixture.directory / "server-active.json").read_text())
    if server["tcp_connections"] != 0:
        raise ProtocolError("server still holds TCP sessions during drain")
    return True


def wait_drained(fixture):
    def drained():
        fixture.healthy()
        if read_state(fixture.directory / "protocol.json")["connected"] != 0:
            return False
        require_server_drained(fixture)
        return True
    scenario.wait_for(drained, DRAIN_WAIT, "TCP closure at client and server")


def wait_port(fixture, tcp_port):
    def applied():
        fixture.healthy()
        output = fixture.execute(fixture.router, "iptables", "-t", "nat", "-S", fixture.chain_prefix + "_TCP")
        # The REDIRECT target emits --to-ports, not --dport.
        return f"--to-ports {tcp_port}" in output
    scenario.wait_for(applied, 15, "interception on the freshly applied TCP port " + str(tcp_port))


def main():
    if len(sys.argv) > 1 and sys.argv[1] == "_traffic":
        return protocol_traffic(sys.argv[2], sys.argv[3])
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--binary", required=True)
    parser.add_argument("--router-pid", type=int, required=True)
    parser.add_argument("--router-id", required=True)
    parser.add_argument("--server", required=True)
    parser.add_argument("--output", required=True)
    parser.add_argument("--scenario", choices=("amneziawg", "vless"), required=True)
    parser.add_argument("--run", type=int, choices=(1, 2, 3), required=True)
    parser.add_argument("--handshake", required=True, help="shared router configuration directory")
    args = parser.parse_args()
    def interrupted(signum, frame):
        raise ProtocolError("protocol run interrupted by signal " + str(signum))
    signal.signal(signal.SIGTERM, interrupted)
    signal.signal(signal.SIGINT, interrupted)
    run(args, new_result(args.scenario, args.run))
    return 0


if __name__ == "__main__":
    try:
        sys.exit(main())
    except Exception as exc:
        print("protocol comparison failed: " + str(exc), file=sys.stderr)
        sys.exit(1)
