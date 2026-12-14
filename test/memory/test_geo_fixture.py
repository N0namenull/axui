import hashlib
import tempfile
import unittest
from pathlib import Path

import geo_fixture


class GeoFixtureTests(unittest.TestCase):
    def test_geosite_catalogs_are_deterministic_and_bounded(self):
        small, small_info = geo_fixture._site_catalog("small", "initial")
        again, _ = geo_fixture._site_catalog("small", "initial")
        changed, changed_info = geo_fixture._site_catalog("small", "refresh")
        self.assertEqual(small, again)
        self.assertNotEqual(hashlib.sha256(small).digest(), hashlib.sha256(changed).digest())
        self.assertEqual((small_info["expanded_records"], small_info["tags"]), (1, ["test"]))
        self.assertNotEqual(small_info["probe_domain"], changed_info["probe_domain"])

        maximum, maximum_info = geo_fixture._site_catalog("max", "initial")
        self.assertEqual(maximum_info["tags"], [f"cat{i}" for i in range(8)])
        self.assertEqual(maximum_info["expanded_records"], 4096)
        self.assertEqual(maximum_info["expanded_domain_bytes"], 4096 * 64)
        self.assertLessEqual(maximum_info["expanded_domain_bytes"], 256 * 1024)
        self.assertTrue(maximum)

    def test_prepare_pins_two_site_revisions_and_appends_only_extra_group(self):
        with tempfile.TemporaryDirectory() as temp:
            config_path = str(Path(temp) / "config.yaml")
            config, evidence = geo_fixture.prepare("unused", config_path, "site", "small")
            initial = evidence["snapshots"]["site"]["initial"]
            refreshed = evidence["snapshots"]["site"]["refresh"]
            for row in (initial, refreshed):
                path = Path(row["path"])
                self.assertEqual(hashlib.sha256(path.read_bytes()).hexdigest(), row["sha256"])
            self.assertNotEqual(initial["digest"], refreshed["digest"])
            self.assertEqual(config["micro_geo"]["site"], initial["digest"])
            self.assertEqual(config["groups"][0]["geosite_tags"], ["test"])
            self.assertEqual(evidence["manifest"]["site"]["initial"]["expanded_records"], 1)

    def test_off_does_not_add_geo_config(self):
        config, evidence = geo_fixture.prepare("unused", "unused", "off", "max")
        self.assertEqual(config, {"groups": []})
        self.assertEqual(evidence["snapshots"], {})


if __name__ == "__main__":
    unittest.main()
