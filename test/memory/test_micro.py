"""Memory spikes between samples and missing peak evidence must fail the gate."""
import unittest

import micro


class MicroMemoryTests(unittest.TestCase):
    def test_apply_peak_survives_rss_drop(self):
        limit = micro.RSS_LIMIT_BYTES
        for peak in (None, limit + 4096):
            with self.subTest(peak=peak), self.assertRaisesRegex(micro.MicroError, 'VmHWM.*reapplied'):
                micro.check_sample({'rss_bytes': limit // 2, 'hwm_bytes': peak}, 'reapplied')

    def test_current_rss_over_limit(self):
        rss = micro.RSS_LIMIT_BYTES + 4096
        with self.assertRaisesRegex(micro.MicroError, 'RSS.*loaded'):
            micro.check_sample({'rss_bytes': rss, 'hwm_bytes': rss}, 'loaded')
