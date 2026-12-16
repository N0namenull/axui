"""Exercise the Linux apk-tools v3 applets against disposable EC signing keys."""

import json
from pathlib import Path
import subprocess
import tempfile
import unittest

import apk


def generate_keys(directory):
    directory.mkdir()
    private = directory / 'axui.key'
    subprocess.run(['openssl', 'genpkey', '-algorithm', 'EC', '-pkeyopt',
                    'ec_paramgen_curve:prime256v1', '-out', private], check=True)
    subprocess.run(['openssl', 'pkey', '-in', private, '-pubout',
                    '-out', directory / 'axui.pem'], check=True)


def metadata(path):
    return json.loads(subprocess.check_output(['apk', 'adbdump', '--format', 'json', path]))


class ApkTest(unittest.TestCase):
    def setUp(self):
        work = tempfile.TemporaryDirectory()
        self.addCleanup(work.cleanup)
        self.work = Path(work.name)
        self.dest = self.work / 'feed'
        self.dest.mkdir()
        self.keys = self.work / 'keys'
        generate_keys(self.keys)
        self.root = self.work / 'root'
        self.files = {
            'usr/lib/axui/axui': b'\x7fELF\x00\xff\x01' * 4096,
            'usr/lib/axui/init.d/axui': b'#!/bin/sh /etc/rc.common\nUSE_PROCD=1\n',
            'usr/lib/axui/package-owner': b'apk\n',
            'lib/upgrade/keep.d/axui': b'/etc/axui/\n',
        }
        for name, data in self.files.items():
            path = self.root / name
            path.parent.mkdir(parents=True, exist_ok=True)
            path.write_bytes(data)
            path.chmod(0o755 if name.startswith('usr/') and path.name == 'axui' else 0o644)
        self.hooks = {hook: f'#!/bin/sh\necho {hook}\n'.encode()
                      for hook in ('preinst', 'postinst', 'prerm', 'postrm')}
        self.depends = ['iptables-nft', 'kmod-nft-nat']
        self.package = self.build('1.2.3')
        self.index = self.dest / 'packages.adb'

    def build(self, version):
        return apk.build(self.dest, self.root, self.hooks, version, 'mipsel_24kc',
                         self.depends, self.keys)

    def test_signed_feed_preserves_payload_permissions_and_lifecycle(self):
        self.build('1.2.4')
        apk.index(self.dest, self.keys)
        trusted = self.work / 'trusted'
        trusted.mkdir()
        (trusted / 'axui.pem').write_bytes((self.keys / 'axui.pem').read_bytes())
        subprocess.run(['apk', 'verify', '--keys-dir', trusted, self.index, self.package], check=True)
        packages = metadata(self.index)['packages']
        self.assertCountEqual([pkg['version'] for pkg in packages], ['1.2.3-r1', '1.2.4-r1'])
        for pkg in packages:
            self.assertEqual(pkg['name'], 'axui')
            self.assertEqual(pkg['arch'], 'mipsel_24kc')
            self.assertCountEqual(pkg['depends'], self.depends)
            self.assertTrue((self.dest / f"axui-{pkg['version']}.apk").is_file())

        package = metadata(self.package)
        self.assertEqual(package['scripts'], {
            'pre-install': '#!/bin/sh\necho preinst\n',
            'post-install': '#!/bin/sh\necho postinst\n',
            'pre-upgrade': '#!/bin/sh\nexport PKG_UPGRADE=1\necho preinst\n',
            'post-upgrade': '#!/bin/sh\nexport PKG_UPGRADE=1\necho postinst\n',
            'pre-deinstall': '#!/bin/sh\necho prerm\n',
            'post-deinstall': '#!/bin/sh\necho postrm\n',
        })
        for directory in package['paths']:
            for entry in [directory, *directory.get('files', [])]:
                self.assertEqual(entry['acl']['user'], 'root')
                self.assertEqual(entry['acl']['group'], 'root')

        extracted = self.work / 'extracted'
        extracted.mkdir()
        subprocess.run(['apk', 'extract', '--keys-dir', trusted, '--no-chown',
                        '--destination', extracted, self.package], check=True)
        actual = {str(path.relative_to(extracted)): path.read_bytes()
                  for path in extracted.rglob('*') if path.is_file()}
        self.assertEqual(actual, self.files)
        for name in self.files:
            self.assertEqual((extracted / name).stat().st_mode, (self.root / name).stat().st_mode)

    def test_foreign_signatures_rejected_for_package_and_index(self):
        apk.index(self.dest, self.keys)
        other = self.work / 'other'
        generate_keys(other)
        for path in (self.package, self.index):
            with self.subTest(path=path.name):
                result = subprocess.run(['apk', 'verify', '--keys-dir', other, path],
                                        capture_output=True)
                self.assertNotEqual(result.returncode, 0)
        self.index.unlink()
        with self.assertRaises(subprocess.CalledProcessError):
            apk.index(self.dest, other)
        self.assertFalse(self.index.exists())

    def test_builder_requires_matching_public_key(self):
        other = self.work / 'other'
        generate_keys(other)
        (self.keys / 'axui.pem').write_bytes((other / 'axui.pem').read_bytes())
        with self.assertRaises(subprocess.CalledProcessError):
            self.build('1.2.4')
