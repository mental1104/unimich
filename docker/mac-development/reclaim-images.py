#!/usr/bin/env python3
"""Reclaim verified Unimich transfers and expired build data under disk pressure. Default is dry-run."""
import argparse
import fcntl
import hashlib
import json
from pathlib import Path
import re
import shutil
import subprocess
import tarfile
import time

from builder_guard import release_exports

STORE = Path.home() / 'Developer/unimich/.cache/server/apple-container/content/blobs/sha256'
PRODUCT = re.compile(r'docker.io/library/(unimich-(?:api|worker|content-index):[\w][\w.-]*)')


def run(*args):
    return subprocess.check_output(args, text=True, timeout=90)


def config_id(image):
    # Docker's image ID is the config digest, not the OCI index or manifest digest.
    variant, = image['variants']
    platform = variant['platform']
    if (platform['os'], platform['architecture']) != ('linux', 'amd64'):
        return None
    digest = variant['digest']
    if not re.fullmatch('sha256:[0-9a-f]{64}', digest):
        return None
    data = (STORE / digest[7:]).read_bytes()
    if 'sha256:' + hashlib.sha256(data).hexdigest() != digest:
        return None
    return json.loads(data)['config']['digest']


def candidates():
    used = {c['configuration']['image']['descriptor']['digest']
            for c in json.loads(run('container', 'list', '-a', '--format', 'json'))}
    for image in json.loads(run('container', 'image', 'list', '--format', 'json')):
        match = PRODUCT.fullmatch(image['configuration']['name'])
        if match and 'sha256:' + image['id'] not in used:
            yield match[1], image


DEV = Path.home() / 'Developer'


def archive_matches(path, remote):
    # Inspect metadata without unpacking layers. Require a single exact product.
    with tarfile.open(path, 'r:') as archive:
        def read_small(name):
            entry = archive.getmember(name)
            if not entry.isfile() or entry.size > 1048576:
                raise ValueError('invalid archive metadata')
            return archive.extractfile(entry).read()

        if 'manifest.json' not in archive.getnames():
            return False
        manifest, = json.loads(read_small('manifest.json'))
        name, = manifest['RepoTags']
        product = PRODUCT.fullmatch(name)
        if not product or product[1] not in remote:
            return False
        config = read_small(manifest['Config'])
        if remote[product[1]] != 'sha256:' + hashlib.sha256(config).hexdigest():
            return False
    digest = hashlib.sha256()
    with path.open('rb') as source:
        for block in iter(lambda: source.read(2 ** 20), b''):
            digest.update(block)
    return path.with_suffix('.tar.sha256').read_text().strip() == digest.hexdigest() + '  ' + path.name


def archives():
    roots = [DEV / 'unimich-deliveries']
    roots.extend(DEV.glob('unimich*/.cache/server/artifacts'))
    for root in roots:
        for path in root.rglob('*.tar'):
            if (path.resolve() == path and path.is_file() and path.with_suffix('.tar.sha256').is_file()
                    and not path.with_suffix('.tar.keep').exists()
                    and not re.search(r'rollback|previous|backup|回退|回滚', str(path), re.I)):
                yield path


def reclaim_archives(paths, remote, apply):
    for path in paths:
        try:
            before = path.stat()
            if not archive_matches(path, remote):
                continue
            print('verified archive', path, before.st_size, flush=True)
            if not apply:
                continue
            busy = subprocess.run(['lsof', '-nP', '--', str(path)], capture_output=True)
            after = path.lstat()
            if (busy.returncode == 1 and not busy.stderr and not busy.stdout
                    and (before.st_dev, before.st_ino, before.st_ctime_ns, before.st_size)
                    == (after.st_dev, after.st_ino, after.st_ctime_ns, after.st_size)
                    and not path.with_suffix('.tar.keep').exists()):
                path.unlink()
                print('removed archive', path, flush=True)
        except (OSError, ValueError, KeyError, TypeError, AttributeError, tarfile.TarError) as error:
            print('skipped archive', path, error, flush=True)


def reclaim_sessions(apply):
    # A finished task opts in explicitly. Age alone never proves completion.
    if shutil.disk_usage(DEV).free >= 80_000_000_000:
        return
    locks = DEV / 'unimich/.cache/ios/locks'
    cutoff = time.time() - 7 * 86400
    for marker in DEV.glob('unimich*/.cache/ios/sessions/*/.finished'):
        if shutil.disk_usage(DEV).free >= 100_000_000_000:
            break
        session = marker.parent
        if marker.resolve() != marker or not re.fullmatch(r'[A-Za-z0-9._-]{1,100}', session.name):
            continue
        try:
            with (locks / ('session-' + session.name + '.lock')).open('a') as lock:
                fcntl.flock(lock, fcntl.LOCK_EX | fcntl.LOCK_NB)
                if not marker.is_file() or marker.stat().st_mtime > cutoff:
                    continue
                for platform in ('simulator', 'device'):
                    if shutil.disk_usage(DEV).free >= 100_000_000_000:
                        return
                    data = session / platform / 'DerivedData'
                    if data.resolve() != data or not data.is_dir():
                        continue
                    if data.stat().st_mtime > cutoff or any(p.lstat().st_mtime > cutoff for p in data.rglob('*')):
                        continue
                    print('expired DerivedData', data, flush=True)
                    if apply:
                        shutil.rmtree(data)
                        (data.parent / 'build.json').unlink(missing_ok=True)
        except (BlockingIOError, FileNotFoundError):
            continue


def reclaim_transfers(apply):
    local = list(candidates())
    paths = list(archives())
    if not local and not paths:
        return
    rows = run('ssh', '-oBatchMode=yes', '-oConnectTimeout=8', 'nas',
               """/usr/local/bin/docker image list --no-trunc --format '{{.Repository}}:{{.Tag}} {{.ID}}'""")
    remote = dict(row.split() for row in rows.splitlines())
    reclaim_archives(paths, remote, apply)
    for tag, image in local:
        if tag not in remote or remote[tag] != config_id(image):
            continue
        print('verified', tag, remote[tag], flush=True)
        if apply:
            current, = json.loads(run('container', 'image', 'inspect', tag))
            if current['id'] == image['id']:
                run('container', 'image', 'delete', tag)
                print('removed', tag, flush=True)


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument('--apply', action='store_true')
    args = parser.parse_args()
    reclaim_sessions(args.apply)
    try:
        reclaim_transfers(args.apply)
    finally:
        # 上一轮可能因构建占用而推迟。即使没有新镜像或 NAS 不可达也要复查。
        release_exports(args.apply)


if __name__ == '__main__':
    main()
