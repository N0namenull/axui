#!/usr/bin/env python3
"""Summarize complete, matched Micro and Geo trials without accepting partial evidence."""

import argparse
import json
from pathlib import Path
import statistics

CASES = ("control-off-small", "candidate-off-small", *(
    f"candidate-{mode}-{size}" for mode in ("site", "ip", "both") for size in ("small", "max")
))
CORE_PHASES = {"cold", "idle", "loaded", "drained", "reapplied"}
LIMIT = 64 * 1024 * 1024
MIB = 1024 * 1024


def require_metric(value, field):
    if type(value) is not int or value <= 0:
        raise ValueError(f"missing or invalid {field}")
    return value


def read_run(directory, uses_geo):
    result = json.loads((directory / "micro.json").read_text())
    state = json.loads((directory / "router-state.json").read_text())
    if result.get("success") is not True or state.get("OOMKilled") is not False:
        raise ValueError(f"{directory.name}: failed daemon or router gate")
    phases = CORE_PHASES | ({"refresh", "unload"} if uses_geo else set())
    if uses_geo:
        mode = directory.name.split("-")[1]
        kinds = {"site", "ip"} if mode == "both" else {mode}
        geo = result["geo"]
        if geo.get("mode") != mode or set(geo.get("snapshots", {})) != kinds:
            raise ValueError(f"{directory.name}: missing pinned snapshots for {mode}")
        for phase in ("cold", "reapplied", "refresh", "unload"):
            evidence = geo["routing"].get(phase, {})
            for kind in kinds:
                match = evidence.get(f"{kind}_match", {})
                nonmatch = evidence.get(f"{kind}_nonmatch", {})
                if (match.get("echo") is not True or nonmatch.get("echo") is not True
                        or bool(match.get("direct_tcp_syn")) != (phase == "unload")
                        or not nonmatch.get("direct_tcp_syn")):
                    raise ValueError(f"{directory.name}: missing routing proof for {kind}/{phase}")
        for kind in kinds:
            if geo["failed_refresh"].get(kind) != {"status": 422, "revision_retained": True}:
                raise ValueError(f"{directory.name}: missing failed refresh proof for {kind}")
    samples = result["samples"]
    cgroup = result["router_cgroup"]
    for phase in sorted(phases):
        if not samples.get(phase) or not cgroup.get(phase):
            raise ValueError(f"{directory.name}: missing raw or cgroup samples for {phase}")
    worst_rss = max(require_metric(row["rss_bytes"], "RSS") for phase in phases for row in samples[phase])
    worst_vmhwm = max(require_metric(row["hwm_bytes"], "VmHWM") for phase in phases for row in samples[phase])
    peak = max(require_metric(cgroup[phase]["peak_bytes"], "cgroup peak") for phase in phases)
    if max(worst_rss, worst_vmhwm) > LIMIT:
        raise ValueError(f"{directory.name}: daemon exceeded 64 MiB")
    traffic = result["traffic"]
    bps = require_metric(traffic["verified_bps"], "throughput")
    if bps < 10_000_000 or result.get("apply_count") != 10:
        raise ValueError(f"{directory.name}: missing throughput or Apply evidence")
    for transport in ("tcp", "udp"):
        require_metric(traffic[f"{transport}_bytes"], f"verified {transport}")
    return {
        "median_loaded_rss_bytes": require_metric(result["phases"]["loaded"]["rss_bytes"], "loaded median RSS"),
        "worst_rss_bytes": worst_rss,
        "worst_vmhwm_bytes": worst_vmhwm,
        "router_cgroup_peak_bytes": peak,
        "verified_bps": bps,
    }


def summarize(root):
    root = Path(root)
    summary, runs = {}, {}
    for case in CASES:
        runs[case] = [read_run(root / f"{case}-{r}", "-off-" not in case) for r in range(1, 4)]
        rows = runs[case]
        summary[case] = {
            "median_loaded_rss_bytes": statistics.median(r["median_loaded_rss_bytes"] for r in rows),
            "worst_rss_bytes": max(r["worst_rss_bytes"] for r in rows),
            "worst_vmhwm_bytes": max(r["worst_vmhwm_bytes"] for r in rows),
            "router_cgroup_peak_bytes": max(r["router_cgroup_peak_bytes"] for r in rows),
            "minimum_verified_bps": min(r["verified_bps"] for r in rows),
        }
    for row in summary.values():
        for baseline in ("control-off-small", "candidate-off-small"):
            row[f"delta_vs_{baseline}_mib"] = {
                metric.removesuffix("_bytes"): round((row[metric] - summary[baseline][metric]) / MIB, 3)
                for metric in ("median_loaded_rss_bytes", "worst_vmhwm_bytes", "router_cgroup_peak_bytes")
            }
    return {"schema_version": 1, "runs": runs, "summary": summary}


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("root", type=Path)
    parser.add_argument("output", type=Path)
    args = parser.parse_args()
    try:
        matrix = summarize(args.root)
    except (OSError, KeyError, ValueError) as err:
        raise SystemExit(f"Geo matrix incomplete: {err}") from err
    args.output.write_text(json.dumps(matrix, indent=2) + "\n")
    print(json.dumps(matrix["summary"], indent=2))


if __name__ == "__main__":
    main()
