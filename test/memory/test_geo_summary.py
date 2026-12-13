import json
from pathlib import Path
import tempfile
import unittest

import geo_summary


class GeoSummaryTest(unittest.TestCase):
    def setUp(self):
        temp = tempfile.TemporaryDirectory()
        self.addCleanup(temp.cleanup)
        self.root = Path(temp.name)
        for case in geo_summary.CASES:
            for run in (1, 2, 3):
                path = self.root / f"{case}-{run}"
                path.mkdir()
                baseline = 28 if case.startswith("control") else 29 if "-off-" in case else 36
                phases = geo_summary.CORE_PHASES if "-off-" in case else geo_summary.CORE_PHASES | {"refresh", "unload"}
                result = {
                    "success": True, "apply_count": 10,
                    "traffic": {"verified_bps": 10_000_000, "tcp_bytes": 100, "udp_bytes": 100},
                    "samples": {p: [{"rss_bytes": baseline * geo_summary.MIB,
                                     "hwm_bytes": (baseline + run) * geo_summary.MIB}] for p in phases},
                    "router_cgroup": {p: {"peak_bytes": (baseline + 2 * run) * geo_summary.MIB} for p in phases},
                    "phases": {"loaded": {"rss_bytes": (baseline + run) * geo_summary.MIB}},
                }
                if "-off-" not in case:
                    mode = case.split("-")[1]
                    kinds = ("site", "ip") if mode == "both" else (mode,)
                    routing = {}
                    for phase in ("cold", "reapplied", "refresh", "unload"):
                        routing[phase] = {}
                        for kind in kinds:
                            routing[phase][f"{kind}_match"] = {"echo": True, "direct_tcp_syn": int(phase == "unload")}
                            routing[phase][f"{kind}_nonmatch"] = {"echo": True, "direct_tcp_syn": 1}
                    result["geo"] = {
                        "mode": mode, "snapshots": dict.fromkeys(kinds), "routing": routing,
                        "failed_refresh": dict.fromkeys(kinds, {"status": 422, "revision_retained": True}),
                    }
                (path / "micro.json").write_text(json.dumps(result))
                (path / "router-state.json").write_text('{"OOMKilled": false}')

    def edit_result(self, case, edit):
        path = self.root / case / "micro.json"
        data = json.loads(path.read_text())
        edit(data)
        path.write_text(json.dumps(data))

    def test_comparison_uses_both_baselines_and_worst_fresh_trial(self):
        summary = geo_summary.summarize(self.root)["summary"]
        combined = summary["candidate-both-max"]
        self.assertEqual(combined["median_loaded_rss_bytes"], 38 * geo_summary.MIB)
        self.assertEqual(combined["worst_vmhwm_bytes"], 39 * geo_summary.MIB)
        self.assertEqual(combined["router_cgroup_peak_bytes"], 42 * geo_summary.MIB)
        self.assertEqual(combined["delta_vs_control-off-small_mib"]["median_loaded_rss"], 8)
        self.assertEqual(combined["delta_vs_candidate-off-small_mib"]["median_loaded_rss"], 7)

    def test_missing_refresh_or_restart_peak_rejects_matrix(self):
        case = "candidate-both-max-3"
        self.edit_result(case, lambda data: data["samples"].pop("refresh"))
        with self.assertRaisesRegex(ValueError, "missing.*refresh"):
            geo_summary.summarize(self.root)
        self.edit_result(case, lambda data: data["samples"].update(refresh=[{
            "rss_bytes": 30 * geo_summary.MIB, "hwm_bytes": geo_summary.LIMIT + 1,
        }]))
        with self.assertRaisesRegex(ValueError, "daemon exceeded 64 MiB"):
            geo_summary.summarize(self.root)

    def test_combined_case_requires_both_snapshots_and_routing(self):
        case = "candidate-both-max-1"
        self.edit_result(case, lambda data: data["geo"]["routing"]["cold"].pop("site_match"))
        with self.assertRaisesRegex(ValueError, "missing routing proof for site/cold"):
            geo_summary.summarize(self.root)

    def test_oom_and_missing_trial_are_not_accepted(self):
        path = self.root / "control-off-small-1" / "router-state.json"
        path.write_text('{"OOMKilled": true}')
        with self.assertRaisesRegex(ValueError, "failed daemon or router gate"):
            geo_summary.summarize(self.root)
        path.unlink()
        with self.assertRaises(FileNotFoundError):
            geo_summary.summarize(self.root)
