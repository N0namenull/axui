"""Accept only the latest public stable release attested by our release workflow."""

import argparse
import hashlib
import json
from pathlib import Path
import re
import subprocess

REPO = 'N0namenull/axui'
FILES = {f'axui-micro-linux-{a}' for a in ('amd64', '386', 'arm64', 'armv5', 'mipsle', 'mipsbe')} | {
    'axui-source.tar.gz', 'axui-notices.tar.gz', 'axui.spdx.json', 'BUILD_INFO.txt',
    'install.sh', 'bootstrap.sh', 'axui.openwrt', 'S99axui',
}


def api(path=''):
    return json.loads(subprocess.check_output(['gh', 'api', f'repos/{REPO}{path}']))


def validate(payload, tag, revision, assets):
    expected = {}
    for line in (payload / 'SHA256SUMS').read_text('ascii').splitlines():
        digest, name = line.split('  ', 1)
        if name not in FILES or name in expected or not re.fullmatch('[a-f0-9]{64}', digest):
            raise ValueError('invalid release manifest')
        expected[name] = digest
    if expected.keys() != FILES or {p.name for p in payload.iterdir()} != assets.keys():
        raise ValueError('incomplete release')
    for name, asset in assets.items():
        path = payload / name
        with path.open('rb') as src:
            digest = hashlib.file_digest(src, 'sha256').hexdigest()
        if (path.stat().st_size != asset['size'] or asset['digest'] != 'sha256:' + digest
                or (name in expected and digest != expected[name])):
            raise ValueError(f'wrong release bytes: {name}')
    identity = (payload / 'BUILD_INFO.txt').read_text().splitlines()[:2]
    if identity != [f'Version: {tag}', f'Commit: {revision}']:
        raise ValueError('wrong build identity')


def fetch(tag, payload):
    if not re.fullmatch(r'v[0-9]+\.[0-9]+\.[0-9]+', tag) or api()['id'] != 1499046551:
        raise ValueError('invalid release request')
    release = api('/releases/latest')
    revision = api(f'/commits/refs/tags/{tag}')['sha']
    if (release['draft'] or release['prerelease'] or release['tag_name'] != tag
            or not re.fullmatch('[a-f0-9]{40}', revision) or release['target_commitish'] != revision
            or api(f'/compare/{revision}...main')['status'] not in ('identical', 'ahead')):
        raise ValueError('release is not the latest stable main build')
    assets = {asset['name']: asset for asset in release['assets'] if asset['state'] == 'uploaded'}
    if assets.keys() != FILES | {'SHA256SUMS'} or len(assets) != len(release['assets']):
        raise ValueError('unexpected release assets')
    payload.mkdir()
    subprocess.run(['gh', 'release', 'download', tag, '--repo', REPO, '--dir', payload], check=True)
    validate(payload, tag, revision, assets)
    # subject-checksums attests each listed artifact, not SHA256SUMS itself.
    for name in sorted(FILES):
        subprocess.run(['gh', 'attestation', 'verify', payload / name, '--repo', REPO,
                        '--signer-workflow', f'{REPO}/.github/workflows/release.yml',
                        '--source-ref', 'refs/heads/main', '--source-digest', revision,
                        '--signer-digest', revision, '--deny-self-hosted-runners'], check=True)


if __name__ == '__main__':
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument('tag')
    parser.add_argument('payload', type=Path)
    args = parser.parse_args()
    fetch(args.tag, args.payload)
