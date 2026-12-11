#!/usr/bin/env python3
"""Aggregate per-run protocol comparison results into results/protocols.json.

Every run must be complete and successful: idle/loaded/drained/reapplied
median RSS, anonymous RSS, peak RSS, and lifetime VmHWM, verified TCP/UDP
bytes, and the confirmed Apply count. A missing run, phase, sample, or
traffic byte fails the aggregate; nothing is silently dropped.
"""
import argparse
import json
from pathlib import Path
import statistics
import sys

PHASES = ("idle", "loaded", "drained", "reapplied")
PROTOCOLS = ("amneziawg", "vless")
RUNS = (1, 2, 3)
PHASE_KEYS = ("rss_bytes", "anon_bytes", "peak_rss_bytes", "vmhwm_bytes")


class ReportError(RuntimeError):
    pass


def validate_run(run, protocol):
    """One complete, successful run. Returns normalized evidence or raises."""
    if not isinstance(run, dict):
        raise ReportError(f"{protocol}: run is not an object")
    if run.get("success") is not True:
        raise ReportError(f"{protocol}: run did not succeed: {run.get('error', 'no error recorded')}")
    if run.get("protocol") != protocol:
        raise ReportError(f"{protocol}: run reports protocol {run.get('protocol')!r}")
    phases = run.get("phases")
    evidence = {}
    for name in PHASES:
        phase = (phases or {}).get(name)
        if not isinstance(phase, dict):
            raise ReportError(f"{protocol}: run is missing phase {name}")
        for key in PHASE_KEYS:
            value = phase.get(key)
            if type(value) is not int or value <= 0:
                raise ReportError(f"{protocol}: phase {name} has invalid {key}: {value!r}")
        samples = phase.get("samples")
        if type(samples) is not int or samples <= 0:
            raise ReportError(f"{protocol}: phase {name} has no memory samples")
        evidence[name] = {key: phase[key] for key in PHASE_KEYS} | {"samples": samples}
    traffic = run.get("traffic") or {}
    tcp, udp = traffic.get("tcp_bytes"), traffic.get("udp_bytes")
    if type(tcp) is not int or tcp <= 0:
        raise ReportError(f"{protocol}: missing verified TCP bytes: {tcp!r}")
    if type(udp) is not int or udp <= 0:
        raise ReportError(f"{protocol}: missing verified UDP bytes: {udp!r}")
    applies = run.get("apply_count")
    if applies != 10:
        raise ReportError(f"{protocol}: expected 10 confirmed Applies, got {applies!r}")
    ports = run.get("applied_intercept_ports") or []
    if len(ports) != applies:
        raise ReportError(f"{protocol}: {len(ports)} recorded intercept ports for {applies} Applies")
    seen = set()
    for cycle, pair in enumerate(ports):
        if not isinstance(pair, list) or len(pair) != 2 or type(pair[0]) is not int or type(pair[1]) is not int:
            raise ReportError(f"{protocol}: invalid intercept port pair at cycle {cycle}: {pair!r}")
        if pair[0] == pair[1] or pair[0] in seen or pair[1] in seen:
            raise ReportError(f"{protocol}: duplicate intercept port in {pair!r}")
        seen.update(pair)
    evidence["traffic"] = {"tcp_bytes": tcp, "udp_bytes": udp}
    evidence["apply_count"] = applies
    return evidence


def summarize(runs, protocol):
    """Median loaded RSS across the three runs plus per-phase medians."""
    loaded = [run["phases"]["loaded"]["rss_bytes"] for run in runs]
    summary = {"runs": len(runs), "median_loaded_rss_bytes": int(statistics.median(loaded))}
    for name in PHASES:
        summary[name + "_median_rss_bytes"] = int(statistics.median(
            run["phases"][name]["rss_bytes"] for run in runs))
        summary[name + "_median_anon_bytes"] = int(statistics.median(
            run["phases"][name]["anon_bytes"] for run in runs))
        summary[name + "_median_peak_rss_bytes"] = int(statistics.median(
            run["phases"][name]["peak_rss_bytes"] for run in runs))
    summary["max_lifetime_vmhwm_bytes"] = max(
        run["phases"][name]["vmhwm_bytes"] for run in runs for name in PHASES)
    return summary


def build_report(directory):
    """Collect results/<protocol>-<run>.json and aggregate; fail on any gap."""
    directory = Path(directory)
    report = {"schema_version": 1, "protocols": {}}
    for protocol in PROTOCOLS:
        runs = []
        for run in RUNS:
            path = directory / f"{protocol}-{run}.json"
            if not path.exists():
                raise ReportError(f"{protocol} run {run} is missing: {path}")
            runs.append(json.loads(path.read_text()))
        evidence = [validate_run(run, protocol) for run in runs]
        report["protocols"][protocol] = {"runs": evidence, "summary": summarize(runs, protocol)}
    lighter = min(report["protocols"][protocol]["summary"]["median_loaded_rss_bytes"]
                  for protocol in PROTOCOLS)
    lighter_protocols = [protocol for protocol in PROTOCOLS
                         if report["protocols"][protocol]["summary"]["median_loaded_rss_bytes"] == lighter]
    report["lighter_by_median_loaded_rss"] = lighter_protocols
    report["note"] = ("Comparison answers only this source/toolchain/workload; it does not "
                      "declare a protocol universally lightest.")
    return report


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--runs", required=True, help="directory with <protocol>-<run>.json files")
    parser.add_argument("--output", required=True)
    args = parser.parse_args()
    try:
        report = build_report(args.runs)
    except (ReportError, json.JSONDecodeError, OSError) as exc:
        print("protocol report failed: " + str(exc), file=sys.stderr)
        return 1
    output = Path(args.output)
    output.parent.mkdir(parents=True, exist_ok=True)
    output.write_text(json.dumps(report, indent=2) + "\n")
    for protocol in PROTOCOLS:
        summary = report["protocols"][protocol]["summary"]
        print(f"{protocol}: median loaded RSS {summary['median_loaded_rss_bytes']} bytes, "
              f"lifetime VmHWM {summary['max_lifetime_vmhwm_bytes']} bytes")
    print("lighter by median loaded RSS: " + ", ".join(report["lighter_by_median_loaded_rss"]))
    return 0


if __name__ == "__main__":
    sys.exit(main())
