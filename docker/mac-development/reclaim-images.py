#!/usr/bin/env python3
"""Reclaim only local Unimich images already present on the NAS. Default is dry-run."""
import argparse
import hashlib
import json
from pathlib import Path
import re
import subprocess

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


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument('--apply', action='store_true')
    args = parser.parse_args()
    local = list(candidates())
    if not local:
        return
    rows = run('ssh', '-oBatchMode=yes', '-oConnectTimeout=8', 'nas',
               """/usr/local/bin/docker image list --no-trunc --format '{{.Repository}}:{{.Tag}} {{.ID}}'""")
    remote = dict(row.split() for row in rows.splitlines())
    for tag, image in local:
        if tag not in remote or remote[tag] != config_id(image):
            continue
        print('verified', tag, remote[tag], flush=True)
        if args.apply:
            current, = json.loads(run('container', 'image', 'inspect', tag))
            if current['id'] == image['id']:
                run('container', 'image', 'delete', tag)
                print('removed', tag, flush=True)


if __name__ == '__main__':
    main()
