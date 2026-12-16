"""Reject corrupt artifacts and wrong-endian router builds before signing."""

import hashlib
from pathlib import Path
import tempfile
import unittest

from build import verify_inputs


class PayloadTest(unittest.TestCase):
    def setUp(self):
        work = tempfile.TemporaryDirectory()
        self.addCleanup(work.cleanup)
        self.payload = Path(work.name)
        self.service = self.payload / 'axui.openwrt'
        self.service.write_bytes(b'#!/bin/sh\n')
        (self.payload / 'S99axui').write_bytes(b'#!/opt/bin/sh\n')
        self.binary = self.payload / 'axui-micro-linux-mipsle'

    def seal(self, byte_order):
        order = 1 if byte_order == 'little' else 2
        header = b'\x7fELF' + bytes([1, order]) + bytes(12) + (8).to_bytes(2, byte_order)
        self.binary.write_bytes(header)
        sums = ''.join(f'{hashlib.sha256(path.read_bytes()).hexdigest()}  {path.name}\n'
                       for path in self.payload.iterdir())
        (self.payload / 'SHA256SUMS').write_text(sums, encoding='ascii')

    def test_correct_checksum_does_not_authorize_big_endian_payload(self):
        self.seal('big')
        with self.assertRaisesRegex(ValueError, 'architecture'):
            verify_inputs(self.payload, {'mipsle'})

    def test_controller_changed_after_download(self):
        self.seal('little')
        verify_inputs(self.payload, {'mipsle'})
        self.service.write_bytes(b'changed')
        with self.assertRaisesRegex(ValueError, 'checksum mismatch: axui.openwrt'):
            verify_inputs(self.payload, {'mipsle'})
