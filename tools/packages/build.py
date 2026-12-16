"""Package an already authenticated Micro payload without rebuilding or stripping it."""

import argparse
import hashlib
from pathlib import Path
import re
import shutil
import subprocess
import tempfile

import apk
import ipk
from hooks import hooks

# Feed directory, package-manager ABI and Micro artifact are distinct namespaces.
ENTWARE = {
    'x64-k3.2': ('x64-3.2', 'amd64'),
    'aarch64-k3.10': ('aarch64-3.10', 'arm64'),
    'armv7sf-k3.2': ('armv7-3.2', 'armv5'),
    'mipselsf-k3.4': ('mipsel-3.4', 'mipsle'),
    'mipssf-k3.4': ('mips-3.4', 'mipsbe'),
}
OPENWRT = {
    'x86_64': 'amd64',
    'aarch64_generic': 'arm64',
    'aarch64_cortex-a53': 'arm64',
    'arm_cortex-a7_neon-vfpv4': 'armv5',
    'mipsel_24kc': 'mipsle',
    'mips_24kc': 'mipsbe',
}
# EI_CLASS, EI_DATA, e_machine. In particular, never exchange MIPS byte orders.
ELF = {'amd64': (2, 1, 62), 'arm64': (2, 1, 183), 'armv5': (1, 1, 40),
       'mipsle': (1, 1, 8), 'mipsbe': (1, 2, 8)}


def verify_inputs(payload, architectures):
    expected = {f'axui-micro-linux-{arch}' for arch in architectures} | {'S99axui', 'axui.openwrt'}
    for line in (payload / 'SHA256SUMS').read_text('ascii').splitlines():
        digest, name = line.split('  ', 1)
        if name not in expected:
            continue
        with (payload / name).open('rb') as src:
            header = src.read(20)
            if name.startswith('axui-micro-linux-'):
                machine = int.from_bytes(header[18:20], 'little' if header[5] == 1 else 'big')
                if header[:4] != b'\x7fELF' or (header[4], header[5], machine) != ELF[name.rsplit('-', 1)[1]]:
                    raise ValueError(f'wrong ELF architecture: {name}')
            src.seek(0)
            if hashlib.file_digest(src, 'sha256').hexdigest() != digest:
                raise ValueError(f'checksum mismatch: {name}')
        expected.remove(name)
    if expected:
        raise ValueError(f'missing checksums: {sorted(expected)}')


def stage(root, payload, platform, manager, arch):
    entware = platform == 'entware'
    prefix = root / ('opt' if entware else 'usr')
    service = (prefix if entware else root) / 'etc/init.d' / ('S99axui' if entware else 'axui')
    binary = prefix / 'bin/axui'
    marker = prefix / 'share/axui/package-owner'
    if platform == 'openwrt':
        # Runtime settings are not package files; sysupgrade must still save them.
        keep = root / 'lib/upgrade/keep.d/axui'
        keep.parent.mkdir(parents=True)
        keep.write_bytes(b'/etc/axui/\\n')
    if manager == 'apk':
        # apk unpacks even after a failed pre-install. Only hooks may claim
        # the public paths; rc.common uses the controller target's basename.
        private = prefix / 'lib/axui'
        service = private / 'init.d/axui'
        binary = private / 'axui'
        marker = private / 'package-owner'
    for path in (service, binary, marker):
        path.parent.mkdir(parents=True, exist_ok=True)
    shutil.copyfile(payload / ('S99axui' if entware else 'axui.openwrt'), service)
    shutil.copyfile(payload / f'axui-micro-linux-{arch}', binary)
    service.chmod(0o755)
    binary.chmod(0o755)
    marker.write_bytes((manager + '\n').encode('ascii'))
    marker.chmod(0o644)


def sign_entware(dest, keys):
    # Stock Entware opkg cannot be relied on to enforce usign. The pinned client
    # checks this second signature before handing a local IPK to opkg.
    signature = dest / 'Packages.pem.sig'
    subprocess.run(['openssl', 'dgst', '-sha256', '-sign', keys / 'axui.key',
                    '-out', signature, dest / 'Packages'], check=True)
    subprocess.run(['openssl', 'dgst', '-sha256', '-verify', keys / 'axui.pem',
                    '-signature', signature, dest / 'Packages'], check=True)


def build(payload, tag, site, keys, *, smoke_only=False):
    if not re.fullmatch(r'v[0-9]+\.[0-9]+\.[0-9]+', tag):
        raise ValueError('expected a stable release tag')
    verify_inputs(payload, {'amd64'} if smoke_only else set(ELF))
    site.mkdir(parents=True)
    (site / 'keys').mkdir()
    for name in ('axui.pem', 'axui.pub'):
        shutil.copyfile(keys / name, site / 'keys' / name)
    feeds = [('entware', feed, abi, arch) for feed, (abi, arch) in ENTWARE.items()]
    feeds.extend((f'openwrt/{release}', abi, abi, arch)
                 for release in ('24.10', '25.12') for abi, arch in OPENWRT.items())
    for channel, feed, abi, arch in feeds:
        if smoke_only and arch != 'amd64':
            continue
        platform = channel.split('/')[0]
        manager, backend = ('apk', apk) if channel == 'openwrt/25.12' else ('opkg', ipk)
        depends = ['iptables'] if platform == 'entware' else ['iptables-nft', 'kmod-nft-nat']
        dest = site / channel / feed
        dest.mkdir(parents=True)
        with tempfile.TemporaryDirectory() as tmp:
            root = Path(tmp) / 'root'
            stage(root, payload, platform, manager, arch)
            package = backend.build(dest, root, hooks(platform, manager), tag[1:], abi, depends, keys)
            print(package, flush=True)
        backend.index(dest, keys)
        if platform == 'entware':
            sign_entware(dest, keys)
    (site / 'version.txt').write_text(tag + '\n', encoding='ascii')


if __name__ == '__main__':
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument('payload', type=Path)
    parser.add_argument('tag')
    parser.add_argument('site', type=Path)
    parser.add_argument('keys', type=Path)
    parser.add_argument('--smoke-only', action='store_true', help='only x86-64 packages for upgrade fixtures')
    args = parser.parse_args()
    build(args.payload.resolve(), args.tag, args.site.resolve(), args.keys.resolve(), smoke_only=args.smoke_only)
