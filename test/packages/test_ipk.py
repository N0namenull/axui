"""Exercise the two opkg layouts and their shared usign trust boundary."""

from email.parser import BytesParser
import gzip
import hashlib
import os
from pathlib import Path
import stat
import subprocess
import tarfile
import tempfile
import unittest

import ipk


class IpkTest(unittest.TestCase):
    def setUp(self):
        work = tempfile.TemporaryDirectory()
        self.addCleanup(work.cleanup)
        self.dest = Path(work.name) / 'feed'
        self.dest.mkdir()
        self.root = Path(work.name) / 'root'
        self.keys = Path(work.name) / 'keys'
        self.keys.mkdir()
        self.hooks = {hook: f'#!/bin/sh\necho {hook}\n'.encode()
                      for hook in ('preinst', 'postinst', 'prerm', 'postrm')}

    def build(self, version='1.2.3', entware=False):
        prefix = 'opt' if entware else 'usr'
        controller = 'opt/etc/init.d/S99axui' if entware else 'etc/init.d/axui'
        self.files = {
            f'{prefix}/bin/axui': (b'\x7fELF\xff\x00' * 4096, 0o755),
            controller: (b'#!/bin/sh\nexit 0\n', 0o755),
            f'{prefix}/share/axui/package-owner': (b'opkg\n', 0o644),
        }
        if not entware:
            self.files['lib/upgrade/keep.d/axui'] = (b'/etc/axui/\n', 0o644)
        for name, (contents, mode) in self.files.items():
            path = self.root / name
            path.parent.mkdir(parents=True, exist_ok=True)
            path.write_bytes(contents)
            path.chmod(mode)
        arch = 'armv7-3.2' if entware else 'mipsel_24kc'
        depends = ['iptables'] if entware else ['iptables-nft', 'kmod-nft-nat']
        return ipk.build(self.dest, self.root, self.hooks, version, arch, depends, self.keys)

    def check_archive(self, package, arch, depends):
        self.assertEqual(package.name, f'axui_1.2.3-1_{arch}.ipk')
        with tarfile.open(package, 'r:gz') as outer:
            self.assertEqual(outer.getnames(), ['./debian-binary', './control.tar.gz', './data.tar.gz'])
            self.assertEqual(outer.extractfile('./debian-binary').read(), b'2.0\n')
            with tarfile.open(fileobj=outer.extractfile('./control.tar.gz'), mode='r:gz') as control:
                fields = BytesParser().parsebytes(control.extractfile('./control').read())
                self.assertEqual(fields['Package'], 'axui')
                self.assertEqual(fields['Version'], '1.2.3-1')
                self.assertEqual(fields['Architecture'], arch)
                self.assertEqual(fields['Depends'], depends)
                self.assertEqual(int(fields['Installed-Size']), sum(len(v) for v, _ in self.files.values()))
                for name, script in self.hooks.items():
                    self.assertEqual(control.extractfile('./' + name).read(), script)
                    self.assertEqual(control.getmember('./' + name).mode, 0o755)
            with tarfile.open(fileobj=outer.extractfile('./data.tar.gz'), mode='r:gz') as data:
                files = {}
                for member in data:
                    self.assertEqual((member.uid, member.gid), (0, 0))
                    if not member.isdir():
                        files[member.name.removeprefix('./')] = data.extractfile(member).read(), member.mode
                expected = {name: (contents, stat.S_IMODE((self.root / name).stat().st_mode))
                            for name, (contents, _) in self.files.items()}
                self.assertEqual(files, expected)

    def test_entware_layout(self):
        self.check_archive(self.build(entware=True), 'armv7-3.2', 'iptables')

    def test_openwrt_layout(self):
        self.check_archive(self.build(), 'mipsel_24kc', 'iptables-nft, kmod-nft-nat')

    def test_rebuild_ignores_staging_timestamps(self):
        package = self.build()
        original = package.read_bytes()
        for path in self.root.rglob('*'):
            os.utime(path, (123456789, 123456789))
        ipk.build(self.dest, self.root, self.hooks, '1.2.3', 'mipsel_24kc',
                  ['iptables-nft', 'kmod-nft-nat'], self.keys)
        self.assertEqual(package.read_bytes(), original)

    def generate_keys(self, name):
        subprocess.run(['usign', '-G', '-s', self.keys / f'{name}.sec',
                        '-p', self.keys / f'{name}.pub', '-c', 'AxUI CI only'], check=True)

    def test_verified_index_binds_both_packages(self):
        self.generate_keys('axui')
        packages = [self.build(), self.build('1.2.4')]
        ipk.index(self.dest, self.keys)
        index = self.dest / 'Packages'
        data = index.read_bytes()
        self.assertEqual(gzip.decompress((self.dest / 'Packages.gz').read_bytes()), data)
        verify = ['usign', '-V', '-p', self.keys / 'axui.pub', '-m', index,
                  '-x', self.dest / 'Packages.sig']
        subprocess.run(verify, check=True)
        records = [BytesParser().parsebytes(record) for record in data.strip().split(b'\n\n')]
        self.assertCountEqual([record['Version'] for record in records], ['1.2.3-1', '1.2.4-1'])
        for record, package in zip(records, packages, strict=True):
            self.assertEqual(record['Filename'], package.name)
            self.assertEqual(int(record['Size']), package.stat().st_size)
            self.assertEqual(record['SHA256sum'], hashlib.sha256(package.read_bytes()).hexdigest())
        index.write_bytes(data.replace(b'1.2.3-1', b'9.9.9-1'))
        self.assertNotEqual(subprocess.run(verify, capture_output=True).returncode, 0)

    def test_legacy_usign_padding_applies_to_both_index_formats(self):
        self.generate_keys('axui')
        package = self.build()
        ipk.index(self.dest, self.keys)
        output = self.dest / 'Packages'
        length = len(output.read_bytes().rstrip(b'\n')) + 2
        # Vary only Filename, so the digest and package Size keep the same width.
        original = package.name
        for residue in (110, 111):
            extra = (residue - 64 - length) % 128
            package = package.rename(self.dest / ('x' * extra + original))
            ipk.index(self.dest, self.keys)
            data = output.read_bytes()
            self.assertEqual(len(data), length + extra + 2)
            self.assertTrue(data.endswith(b'\n\n\n\n'))
            self.assertEqual(gzip.decompress((self.dest / 'Packages.gz').read_bytes()), data)

    def test_builder_rejects_mismatched_trust_anchor(self):
        self.build()
        self.generate_keys('axui')
        self.generate_keys('other')
        (self.keys / 'other.pub').replace(self.keys / 'axui.pub')
        with self.assertRaises(subprocess.CalledProcessError):
            ipk.index(self.dest, self.keys)
