#!/usr/bin/env python3
"""Deterministic local GeoSite/GeoIP inputs and live routing probes."""
from __future__ import annotations

import hashlib
import json
import os
from pathlib import Path
import shutil
import socket

import sys
import time

import protocol
import scenario

COUNTRIES = ("US", "CA", "GB", "DE", "JP", "AU", "BR", "ZA")
SITE_SMALL = "fixture-small.example"
SITE_CHANGED = "fixture-changed.example"
SITE_PREFIX = "geo-fixture-"
SITE_SHA256 = {
    ("small", "initial"): "468b30e10428366871e8e5c9a0c1fad2a9c0fcb3e11004e2cdda0b66de12034e",
    ("small", "refresh"): "a9df62b1129f2caf7d3c0537e89de35adcb305600251104373e8a24229383423",
    ("max", "initial"): "eb0e5d87f970dc909729c6a9570f1deb997d665c321698202c70b55d71414df1",
    ("max", "refresh"): "03644b329f2cd5f67156328ad189b292473615ee85cf94165abb7368df4bcf8c",
}
PORT = scenario.PORT
IP_OLD = "203.0.113.84"
IP_NEW = "203.0.113.85"
IP_NONMATCH = "203.0.113.83"


def _varint(value: int) -> bytes:
    out = bytearray()
    while value > 0x7f:
        out.append((value & 0x7f) | 0x80)
        value >>= 7
    out.append(value)
    return bytes(out)


def _field(number: int, payload: bytes) -> bytes:
    return _varint(number << 3 | 2) + _varint(len(payload)) + payload


def _domain(size: str, tag_index: int, index: int, revision: str = "initial") -> str:
    if size == "small":
        return SITE_CHANGED if revision == "refresh" else SITE_SMALL
    if index == 0:
        stem = f"{SITE_PREFIX}probe-{revision}-{tag_index:02d}"
    else:
        stem = f"{SITE_PREFIX}{tag_index:02d}-{index:04d}"
    return stem + "a" * (63 - len(stem) - len(".example")) + ".example"


def _site_catalog(size: str, revision: str) -> tuple[bytes, dict]:
    """Encode the GeoSiteList protobuf used by V2Ray, without generated code."""
    tags = ("test",) if size == "small" else tuple(f"cat{i}" for i in range(8))
    per_tag = 1 if size == "small" else 512
    entries = []
    matching = _domain(size, 0, 0, revision)
    domain_bytes = 0
    for tag_index, tag in enumerate(tags):
        records = []
        for index in range(per_tag):
            domain = _domain(size, tag_index, index, revision).encode("ascii")
            # GeoSite.Domain: Full=3, value=field 2.
            record = bytes((8, 3)) + _field(2, domain)
            domain_bytes += len(domain) + 1
            records.append(_field(2, record))
        site = _field(1, tag.encode("ascii")) + b"".join(records)
        entries.append(_field(1, site))
    raw = b"".join(entries)
    return raw, {"tags": list(tags), "records_per_tag": per_tag,
                 "expanded_records": len(tags) * per_tag,
                 "expanded_domain_bytes": domain_bytes,
                 "probe_domain": matching, "revision": revision}


def _digest(path: Path) -> str:
    h = hashlib.sha256()
    with path.open("rb") as stream:
        for block in iter(lambda: stream.read(1024 * 1024), b""):
            h.update(block)
    return h.hexdigest()


def _install_snapshot(config_path: str, kind: str, source: Path) -> tuple[str, str]:
    digest = _digest(source)
    directory = Path(config_path + ".geo") / kind
    directory.mkdir(parents=True, exist_ok=True)
    destination = directory / digest
    if not destination.exists():
        shutil.copyfile(source, destination)
    return digest, str(destination)


def prepare(binary_path, config_path, mode, size):
    """Prepare content-addressed snapshots and return config extras/evidence."""
    if mode not in ("off", "site", "ip", "both") or size not in ("small", "max"):
        raise ValueError(f"unsupported Geo fixture: mode={mode!r} size={size!r}")
    del binary_path  # Inputs are generated deterministically, independent of binary.
    evidence = {"mode": mode, "size": size, "inputs_dir": os.environ.get("KP_GEO_FIXTURE_INPUTS"),
                "snapshots": {}, "routing": {}, "failed_refresh": {}}
    config = {"groups": []}
    if mode == "off":
        return config, evidence
    if mode in ("site", "both"):
        evidence["snapshots"]["site"] = {}
        for revision in ("initial", "refresh"):
            raw, info = _site_catalog(size, revision)
            digest = hashlib.sha256(raw).hexdigest()
            if digest != SITE_SHA256[size, revision]:
                raise scenario.ScenarioError(f"GeoSite checksum mismatch for {size}/{revision}")
            path = Path(config_path + ".geo") / "site" / digest
            path.parent.mkdir(parents=True, exist_ok=True)
            path.write_bytes(raw)
            evidence["snapshots"]["site"][revision] = {
                **info, "bytes": len(raw), "path": str(path), "sha256": digest,
                "digest": digest, "source": "synthetic GeoSite fixture v1",
            }
        active_site = evidence["snapshots"]["site"]["initial"]
        config["micro_geo"] = {"site": active_site["digest"]}
        config["groups"].append({"name": "GeoSite fixture", "target": protocol.TAG, "geosite_tags": active_site["tags"]})
    if mode in ("ip", "both"):
        input_dir = os.environ.get("KP_GEO_FIXTURE_INPUTS")
        if not input_dir:
            raise RuntimeError("KP_GEO_FIXTURE_INPUTS is required for GeoIP fixtures")
        config.setdefault("micro_geo", {})
        evidence["snapshots"]["ip"] = {}
        for revision, filename in (("initial", f"ip-{size}-initial.mmdb"), ("refresh", f"ip-{size}-refresh.mmdb")):
            source = Path(input_dir) / filename
            if not source.is_file():
                raise FileNotFoundError(f"missing generated GeoIP input {source}")
            digest, destination = _install_snapshot(config_path, "ip", source)
            evidence["snapshots"]["ip"][revision] = {"path": destination, "source": str(source), "bytes": source.stat().st_size, "sha256": digest, "digest": digest,
                "countries": list(COUNTRIES[:1] if size == "small" else COUNTRIES), "prefixes_per_country": 1 if size == "small" else 512,
                "expanded_rules": 1 if size == "small" else 4096}
        active = evidence["snapshots"]["ip"]["initial"]
        config["micro_geo"]["ip"] = active["digest"]
        config["groups"].append({"name": "GeoIP fixture", "target": protocol.TAG, "countries": active["countries"]})

    evidence["manifest"] = {kind: {revision: {k: v for k, v in value.items() if k != "path"}
                                   for revision, value in snapshots.items()}
                             for kind, snapshots in evidence["snapshots"].items()}
    return config, evidence


def _server():
    """Owned HTTP-like byte echo listener for the WAN geo probe addresses."""
    import threading
    listeners = []
    for address in (IP_NONMATCH, IP_OLD, IP_NEW):
        listener = socket.socket()
        listener.setsockopt(socket.SOL_SOCKET, socket.SO_REUSEADDR, 1)
        listener.bind((address, PORT))
        listener.listen(32)
        listeners.append(listener)
    def serve(listener):
        while True:
            conn, _ = listener.accept()
            with conn:
                conn.settimeout(4)
                while True:
                    data = conn.recv(4096)
                    if not data:
                        break
                    conn.sendall(data)
    for listener in listeners:
        threading.Thread(target=serve, args=(listener,), daemon=True).start()
    while True:
        time.sleep(3600)


def _exchange(fixture, address, host):
    result = fixture.execute(fixture.client, sys.executable, __file__, "_client", address, host)
    return result.strip() == "ok"


def _counter(fixture):
    listing = fixture.execute(fixture.wan, "iptables", "-nvxL", "GEO_PROBE")
    for line in listing.splitlines():
        fields = line.split()
        if len(fields) > 2 and fields[2] == "RETURN":
            return int(fields[0])
    raise scenario.ScenarioError("Geo probe packet counter missing")


def _route(fixture, address, host, tunnel):
    fixture.execute(fixture.wan, "iptables", "-Z", "GEO_PROBE")
    echo = _exchange(fixture, address, host)
    packets = _counter(fixture)
    if not echo or bool(packets) == tunnel:
        route = "tunnel" if tunnel else "direct"
        raise scenario.ScenarioError(f"Geo route for {host} at {address} must echo over {route}; echo={echo}, direct_syn={packets}")
    return {"echo": echo, "direct_tcp_syn": packets}


def _reject_refresh(fixture, config, kind):
    # Check the status as well as routing; a broken curl request must not count
    # as a successful negative test of the daemon's rollback boundary.
    draft = {**config, "micro_geo": {**config["micro_geo"], kind: "0" * 64}}
    reply = fixture.execute(fixture.router, "curl", "--silent", "--show-error", "--max-time", "15",
                            "-H", "Authorization: Bearer " + fixture.token, "-X", "PUT",
                            "-H", "Content-Type: application/json", "--data-binary", json.dumps(draft),
                            "--write-out", "\n%{http_code}", "http://127.0.0.1:8086/api/config")
    body, _, code = reply.rpartition("\n")
    if code != "422" or f"micro_geo.{kind}" not in json.loads(body).get("error", ""):
        raise scenario.ScenarioError(f"missing Geo {kind} snapshot did not produce the expected rejection")
    if fixture.api("config").get("micro_geo") != config["micro_geo"]:
        raise scenario.ScenarioError(f"rejected Geo {kind} refresh changed the active revision")
    return {"status": int(code), "revision_retained": True}


def _start_probe_service(fixture):
    addresses = (IP_NONMATCH, IP_OLD, IP_NEW)
    for address in addresses:
        fixture.ip(fixture.wan, "addr", "add", address + "/32", "dev", "lo")
    fixture.launch(fixture.wan, "geo-probe", sys.executable, __file__, "_server")
    scenario.wait_for(
        lambda: fixture.execute(fixture.wan, sys.executable, __file__, "_client", IP_NONMATCH, "ready.example"),
        5, "Geo probe service",
    )
    fixture.execute(fixture.wan, "iptables", "-N", "GEO_PROBE")
    fixture.execute(fixture.wan, "iptables", "-I", "INPUT", "-i", "eth0", "-p", "tcp", "--syn",
                    "--dport", str(PORT), "-j", "GEO_PROBE")
    fixture.execute(fixture.wan, "iptables", "-A", "GEO_PROBE", "-j", "RETURN")
    return {"addresses": list(addresses), "port": PORT}


def probe(fixture, evidence, *, phase):
    """Prove forwarding, revision replacement, and fail-closed refresh."""
    snapshots = evidence["snapshots"]
    if not snapshots:
        return
    if phase == "cold":
        evidence["probe_service"] = _start_probe_service(fixture)
    elif phase == "refresh":
        config = fixture.api("config")
        config["micro_geo"] = {kind: revisions["refresh"]["digest"] for kind, revisions in snapshots.items()}
        fixture.api("config", config)
        fixture.healthy()

    rows = {}
    def verify_current():
        refresh = phase in ("refresh", "unload")
        revision = "refresh" if refresh else "initial"
        tunnel = phase != "unload"
        if "site" in snapshots:
            hostname = snapshots["site"][revision]["probe_domain"]
            rows["site_match"] = _route(fixture, IP_NONMATCH, hostname, tunnel)
            rows["site_nonmatch"] = _route(fixture, IP_NONMATCH, "not-in-geo-fixture.example", False)
            if phase == "refresh":
                rows["site_previous"] = _route(fixture, IP_NONMATCH, snapshots["site"]["initial"]["probe_domain"], False)
        if "ip" in snapshots:
            address = IP_NEW if refresh else IP_OLD
            rows["ip_match"] = _route(fixture, address, "ip-fixture.example", tunnel)
            rows["ip_nonmatch"] = _route(fixture, IP_NONMATCH, "ip-fixture.example", False)
            if phase == "refresh":
                rows["ip_previous"] = _route(fixture, IP_OLD, "ip-fixture.example", False)

    verify_current()
    if phase == "refresh":
        current = fixture.api("config")
        evidence["failed_refresh"] = {kind: _reject_refresh(fixture, current, kind) for kind in snapshots}
        # Re-probe after a valid snapshot was replaced and a missing update refused.
        verify_current()
    evidence["routing"][phase] = rows


def _client(address, host):
    payload = (f"GET /geo-probe HTTP/1.1\r\nHost: {host}\r\nX-Geo-Probe: {host}\r\n\r\n").encode()
    with socket.create_connection((address, PORT), timeout=3) as sock:
        sock.settimeout(3)
        sock.sendall(payload)
        received = bytearray()
        while len(received) < len(payload):
            data = sock.recv(len(payload) - len(received))
            if not data:
                break
            received.extend(data)
    if bytes(received) != payload:
        raise RuntimeError("echo payload mismatch")
    print("ok")


if __name__ == "__main__" and sys.argv[1:] == ["_server"]:
    _server()
elif __name__ == "__main__" and len(sys.argv) == 4 and sys.argv[1] == "_client":
    _client(sys.argv[2], sys.argv[3])
