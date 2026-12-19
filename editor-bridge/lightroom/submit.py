"""Submit one job to the running Unimich Lightroom Classic plug-in."""
import argparse
import json
import math
import os
import re
import time
import uuid
from datetime import datetime, timezone
from pathlib import Path

ROOT = Path.home() / 'Unimich Media/Lightroom'


def encode(value):
    """Typed prefix stream. No Lua code evaluation."""
    if isinstance(value, str):
        return 's' + value.encode().hex() + '\n'
    if isinstance(value, bool):
        return 'b' + str(int(value)) + '\n'
    if isinstance(value, (float, int)) and math.isfinite(value):
        return 'n' + str(value) + '\n'
    if isinstance(value, list):
        value = dict(enumerate(value, 1))
    if isinstance(value, dict):
        return 't' + str(len(value)) + '\n' + ''.join(
            encode(k) + encode(v) for k, v in value.items())
    raise ValueError('Unsupported develop value')


def identifier(value):
    return str(uuid.UUID(value))


def submit(args):
    site = (ROOT / 'site').read_text()
    session = (ROOT / 'active').read_text()
    if not re.fullmatch('[a-fA-F0-9]{64}', site) or identifier(session) != session.lower():
        raise ValueError('Invalid Lightroom session')
    if not re.fullmatch('[a-zA-Z0-9]+', args.ext):
        raise ValueError('Invalid extension')
    catalog = str(Path(args.catalog).expanduser().absolute())
    if '\n' in catalog or not catalog.lower().endswith('.lrcat'):
        raise ValueError('Catalog file required')
    directory = ROOT / 'annual' / args.edit
    manifest = dict(source=args.asset, edit=args.edit, style=args.style, site=site,
                    notes=args.notes, catalog=catalog, extension=args.ext,
                    export=dict(format='JPEG', quality=0.95, colorSpace='sRGB', resize=False))
    if args.parent:
        manifest['parent'] = args.parent
    if args.restore:
        original = directory.parent / args.restore
        prior = json.loads((original / 'manifest.json').read_text())
        if not (original / 'done').exists() or prior['source'] != args.asset or prior['site'] != site:
            raise ValueError('Restore source mismatch')
        manifest['restoredFrom'] = args.restore
        settings = json.loads((original / 'develop.json').read_text())
    else:
        settings = json.loads(args.settings)
    if not isinstance(settings, dict) or not settings:
        raise ValueError('Expected a nonempty object')
    request = '\n'.join([site, catalog, args.asset + '.' + args.ext, args.edit, encode(settings)])
    if directory.exists():
        old = json.loads((directory / 'manifest.json').read_text())
        old.pop('createdAt')
        if old != manifest or (directory / 'request').read_text() != request:
            raise ValueError('Edit ID already used for a different request')
    else:
        directory.mkdir(parents=True)
        manifest['createdAt'] = datetime.now(timezone.utc).isoformat()
        (directory / 'manifest.json').write_text(json.dumps(manifest, ensure_ascii=False, indent=2))
        (directory / 'request').write_text(request)
    print(directory, flush=True)
    end = time.monotonic() + args.timeout
    pending = ROOT / (session + '.annual')
    while time.monotonic() < end:
        if (directory / 'done').exists():
            return
        if (directory / 'error').exists():
            raise RuntimeError((directory / 'error').read_text())
        if not (directory / 'started').exists() and not pending.exists():
            tmp = ROOT / (str(uuid.uuid4()) + '.tmp')
            tmp.write_text(args.edit)
            try:
                os.link(tmp, pending)
            except FileExistsError:
                pass
            finally:
                tmp.unlink()
        time.sleep(0.5)
    raise TimeoutError('Check Lightroom session and job files before retrying')


if __name__ == '__main__':
    parser = argparse.ArgumentParser()
    for field in ['catalog', 'style', 'notes', 'ext']:
        parser.add_argument('--' + field, required=True)
    for field in ['asset', 'edit', 'parent']:
        parser.add_argument('--' + field, type=identifier, required=field != 'parent')
    group = parser.add_mutually_exclusive_group(required=True)
    group.add_argument('--settings')
    group.add_argument('--restore', type=identifier)
    parser.add_argument('--timeout', type=int, default=300)
    submit(parser.parse_args())
