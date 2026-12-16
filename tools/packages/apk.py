"""Build and verify OpenWrt 25.12 packages with the apk-tools v3 host applets."""

from contextlib import contextmanager
import filecmp
import os
from pathlib import Path
import shutil
import subprocess
import tempfile


@contextmanager
def _workspace(keys):
    # Trust only the publication key, never the build host's apk configuration.
    with tempfile.TemporaryDirectory() as tmp:
        work = Path(tmp)
        trust = work / 'etc/apk/keys'
        trust.mkdir(parents=True)
        shutil.copyfile(keys / 'axui.pem', trust / 'axui.pem')
        yield work


def _apk(work, command, *args):
    subprocess.run(['apk', command, '--root', work, *args], check=True,
                   env={**os.environ, 'APK_CONFIG': os.devnull})


def _scripts(work, hooks):
    for name, hook in (('pre-install', 'preinst'), ('post-install', 'postinst'),
                       ('pre-upgrade', 'preinst'), ('post-upgrade', 'postinst'),
                       ('pre-deinstall', 'prerm'), ('post-deinstall', 'postrm')):
        data = hooks[hook]
        if name.endswith('-upgrade'):
            # OpenWrt's SDK sets PKG_UPGRADE in addition to apk's version arguments.
            data = data.replace(b'\n', b'\nexport PKG_UPGRADE=1\n', 1)
        path = work / name
        path.write_bytes(data)
        yield '--script'
        yield f'{name}:{path}'


def build(dest, root, hooks, version, arch, depends, keys) -> Path:
    """Sign the staged tree, then authenticate and compare its extracted files."""
    package = dest / f'axui-{version}-r1.apk'
    with _workspace(keys) as work:
        # Static apk cannot use LD_PRELOAD fakeroot. It resolves staged numeric
        # IDs through --root, so map the unprivileged builder to root:root there.
        owner = root.stat()
        (work / 'etc/passwd').write_text(f'root:x:{owner.st_uid}:{owner.st_gid}::/:/bin/sh\n', encoding='ascii')
        (work / 'etc/group').write_text(f'root:x:{owner.st_gid}:\n', encoding='ascii')
        _apk(work, 'mkpkg', '--sign-key', keys / 'axui.key', '--compression', 'deflate',
             '--info', 'name:axui', '--info', f'version:{version}-r1', '--info', f'arch:{arch}',
             '--info', 'description:AxUI Micro selective routing with a local web panel',
             '--info', 'license:GPL-3.0-only', '--info', 'origin:axui',
             '--info', 'url:https://github.com/N0namenull/axui',
             '--info', f'depends:{" ".join(depends)}', *_scripts(work, hooks),
             '--no-xattrs', '--files', root, '--output', package)
        extracted = work / 'extracted'
        extracted.mkdir()
        _apk(work, 'extract', '--no-chown', '--destination', extracted, package)
        for source in root.rglob('*'):
            if source.is_file():
                name = source.relative_to(root)
                if not filecmp.cmp(source, extracted / name, shallow=False):
                    raise ValueError(f'APK payload mismatch: {name}')
    return package


def index(dest, keys):
    """Authenticate every package before signing the per-architecture index."""
    packages = sorted(dest.glob('*.apk'))
    if not packages:
        raise ValueError(f'no APK packages in {dest}')
    output = dest / 'packages.adb'
    with _workspace(keys) as work:
        _apk(work, 'verify', *packages)
        _apk(work, 'mkndx', '--sign-key', keys / 'axui.key', '--compression', 'deflate',
             '--output', output, *packages)
        _apk(work, 'verify', output)
