"""Exercise the local verification boundary before GitHub provenance checks."""

import hashlib
from pathlib import Path
import tempfile
import unittest

from fetch import FILES, validate


class ReleaseFilesTest(unittest.TestCase):
    def setUp(self):
        work = tempfile.TemporaryDirectory()
        self.addCleanup(work.cleanup)
        self.root = Path(work.name)
        self.revision = 'b' * 40
        self.assets = {}
        for name in FILES:
            self.put(name, name.encode())
        self.put('BUILD_INFO.txt', f'Version: v1.2.3\nCommit: {self.revision}\n'.encode())
        self.sums = ''.join(f"{self.assets[name]['digest'][7:]}  {name}\n" for name in sorted(FILES))
        self.put('SHA256SUMS', self.sums.encode())

    def put(self, name, data):
        (self.root / name).write_bytes(data)
        self.assets[name] = {'digest': 'sha256:' + hashlib.sha256(data).hexdigest(), 'size': len(data)}

    def test_controller_replaced_even_with_matching_api_digest(self):
        validate(self.root, 'v1.2.3', self.revision, self.assets)
        self.put('axui.openwrt', b'different controller')
        with self.assertRaisesRegex(ValueError, 'axui.openwrt'):
            validate(self.root, 'v1.2.3', self.revision, self.assets)

    def test_duplicate_manifest_entry(self):
        self.put('SHA256SUMS', (self.sums + self.sums).encode())
        with self.assertRaisesRegex(ValueError, 'invalid release manifest'):
            validate(self.root, 'v1.2.3', self.revision, self.assets)

    def test_wrong_tag_revision(self):
        with self.assertRaisesRegex(ValueError, 'wrong build identity'):
            validate(self.root, 'v1.2.3', 'c' * 40, self.assets)
