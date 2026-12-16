"""Build tar-based Entware and OpenWrt IPKs and their signed opkg index."""

import gzip
import hashlib
import io
from pathlib import Path
import stat
import subprocess
import tarfile
import tempfile


def _archive(path, entries):
    # Both opkg implementations expect plain ustar headers, not ar or PAX.
    # Construct headers rather than inheriting the builder's uid, gid or times.
    with (path.open('wb') as raw,
          gzip.GzipFile(filename='', fileobj=raw, mode='wb', compresslevel=6, mtime=0) as compressed,
          tarfile.open(fileobj=compressed, mode='w', format=tarfile.USTAR_FORMAT) as archive):
        for name, (source, mode) in entries.items():
            info = tarfile.TarInfo('./' + name)
            info.uname = info.gname = 'root'
            info.mode = mode
            if isinstance(source, bytes):
                info.size = len(source)
                archive.addfile(info, io.BytesIO(source))
            elif source.is_dir():
                info.type = tarfile.DIRTYPE
                archive.addfile(info)
            else:
                info.size = source.stat().st_size
                with source.open('rb') as stream:
                    archive.addfile(info, stream)


def _member(archive, name):
    # Stop at control.tar.gz when indexing; don't inflate the daemon to look up metadata.
    for member in archive:
        if member.name == './' + name and member.isfile():
            return archive.extractfile(member)
    raise ValueError(f'missing IPK member: {name}')


def _verify_payload(package, entries):
    remaining = entries.copy()
    with (tarfile.open(package, 'r:gz') as outer,
          tarfile.open(fileobj=_member(outer, 'data.tar.gz'), mode='r:gz') as payload):
        for member in payload:
            name = member.name.removeprefix('./')
            if name not in remaining:
                raise ValueError(f'unexpected IPK entry: {name}')
            source, mode = remaining.pop(name)
            if (member.mode, member.uid, member.gid) != (mode, 0, 0):
                raise ValueError(f'IPK permissions mismatch: {name}')
            if source.is_dir() and member.isdir():
                continue
            if not member.isfile() or not source.is_file():
                raise ValueError(f'IPK type mismatch: {name}')
            with source.open('rb') as original, payload.extractfile(member) as extracted:
                expected = hashlib.file_digest(original, 'sha256').digest()
                if hashlib.file_digest(extracted, 'sha256').digest() != expected:
                    raise ValueError(f'IPK payload mismatch: {name}')
    if remaining:
        raise ValueError(f'missing IPK entries: {sorted(remaining)}')


def build(dest, root, hooks, version, arch, depends, keys) -> Path:
    """Package the staged files unchanged. opkg authenticates them via the index."""
    entries = {}
    installed_size = 0
    for path in sorted(root.rglob('*')):
        info = path.lstat()
        if stat.S_ISREG(info.st_mode):
            installed_size += info.st_size
            mode = stat.S_IMODE(info.st_mode)
        elif stat.S_ISDIR(info.st_mode):
            mode = 0o755
        else:
            raise ValueError(f'unsupported IPK entry: {path}')
        entries[path.relative_to(root).as_posix()] = path, mode

    control = f'''Package: axui
Version: {version}-1
Depends: {', '.join(depends)}
Section: net
Priority: optional
Maintainer: AxUI maintainers
License: GPL-3.0-only
URL: https://github.com/N0namenull/axui
Architecture: {arch}
Installed-Size: {installed_size}
Description: AxUI Micro selective routing with a local web panel
'''.encode('ascii')
    package = dest / f'axui_{version}-1_{arch}.ipk'
    with tempfile.TemporaryDirectory() as tmp:
        metadata = Path(tmp) / 'control.tar.gz'
        data = Path(tmp) / 'data.tar.gz'
        scripts = {name: (hooks[name], 0o755) for name in ('preinst', 'postinst', 'prerm', 'postrm')}
        _archive(metadata, {'control': (control, 0o644), **scripts})
        _archive(data, entries)
        _archive(package, {'debian-binary': (b'2.0\n', 0o644),
                           metadata.name: (metadata, 0o644), data.name: (data, 0o644)})
    _verify_payload(package, entries)
    return package


def _record(package):
    with (tarfile.open(package, 'r:gz') as outer,
          tarfile.open(fileobj=_member(outer, 'control.tar.gz'), mode='r:gz') as metadata):
        control = _member(metadata, 'control').read()
    with package.open('rb') as stream:
        checksum = hashlib.file_digest(stream, 'sha256').hexdigest()
    return control + (f'Filename: {package.name}\nSize: {package.stat().st_size}\n'
                      f'SHA256sum: {checksum}\n\n').encode('ascii')


def index(dest, keys):
    """Sign and verify uncompressed Packages; opkg downloads its gzip equivalent."""
    data = b''.join(_record(package) for package in sorted(dest.glob('*.ipk')))
    if not data:
        raise ValueError(f'no IPK packages in {dest}')
    # Match OpenWrt's workaround for SHA-512 padding in older usign clients.
    if (64 + len(data)) % 128 in (110, 111):
        data += b'\n\n'
    output = dest / 'Packages'
    output.write_bytes(data)
    signature = dest / 'Packages.sig'
    subprocess.run(['usign', '-S', '-s', keys / 'axui.sec', '-m', output, '-x', signature], check=True)
    subprocess.run(['usign', '-V', '-p', keys / 'axui.pub', '-m', output, '-x', signature], check=True)
    (dest / 'Packages.gz').write_bytes(gzip.compress(data, mtime=0))
