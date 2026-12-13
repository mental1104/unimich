"""Coordinate Mac image builds and release unlinked Apple Container exports."""
import fcntl
import json
import os
from pathlib import Path
import re
import shutil
import subprocess
import sys
import time

# Apple Container 的数据和构建器由所有 worktree 共用。
CACHE = Path.home() / 'Developer/unimich/.cache/server'
ROOT = CACHE / 'apple-container'
DISK = ROOT / 'containers/buildkit/rootfs.ext4'
LOCK = CACHE / 'builder.lock'


def build(args):
    CACHE.mkdir(parents=True, exist_ok=True)
    with LOCK.open('a') as lock:
        fcntl.flock(lock, fcntl.LOCK_SH)
        os.set_inheritable(lock.fileno(), True)
        os.execvp('container', ['container', 'build', *args])


def held_exports(require_vm=False):
    result = subprocess.run(['lsof', '-nP', '-c', '/^com[.]apple[.]Virtualization/', '-F0pftiksn'],
                            capture_output=True, timeout=30)
    if not require_vm and result.returncode == 1 and not result.stdout and not result.stderr:
        return {}
    result.check_returncode()
    if result.stderr:
        raise RuntimeError('incomplete VM file inventory')
    return parse_exports(os.fsdecode(result.stdout), require_vm)


def parse_exports(output, require_vm=False):
    # 只认同一台 VM 打开的 BuildKit 根盘和已经取消链接的内部导出文件。
    pattern = re.compile(re.escape(str(ROOT / 'builder')) + r'/[0-9a-fA-F-]{36}/out\.tar')
    owners = set()
    exports = {}
    pid = None
    for record in output.split('\0\n'):
        fields = {field[0]: field[1:] for field in record.split('\0') if field}
        if 'p' in fields:
            pid = fields['p']
        if not pid or fields.get('t') != 'REG':
            continue
        name = fields.get('n', '')
        if name == str(DISK):
            owners.add(pid)
        elif fields.get('k') == '0' and pattern.fullmatch(name):
            exports[pid, fields['i']] = int(fields['s'])
    if require_vm and not owners:
        raise RuntimeError('builder VM not visible')
    if len(owners) > 1:
        raise RuntimeError('ambiguous builder VM')
    return {key: size for key, size in exports.items() if key[0] in owners}


def running():
    rows = json.loads(subprocess.check_output(['container', 'builder', 'status', '--format', 'json'], timeout=30))
    return (len(rows) == 1 and rows[0]['id'] == 'buildkit' and rows[0]['status']['state'] == 'running'
            and rows[0]['configuration']['initProcess']['executable'] == '/usr/local/bin/container-builder-shim')


def busy():
    # 旧工作区和直接调用 CLI 的任务可能没有共享锁。
    commands = subprocess.check_output(['ps', '-axww', '-o', 'comm='], text=True, timeout=10)
    return (any(Path(cmd.strip()).name in {'container', 'buildctl', 'build'} for cmd in commands.splitlines())
            or any((ROOT / 'builder').iterdir()))


def release_exports(apply):
    held = held_exports()
    if not held:
        return
    print('unlinked builder exports', len(held), 'logical_bytes', sum(held.values()), flush=True)
    if not apply:
        return
    with LOCK.open('a') as lock:
        try:
            fcntl.flock(lock, fcntl.LOCK_EX | fcntl.LOCK_NB)
        except BlockingIOError:
            print('builder locked, deferred', flush=True)
            return
        if not running() or held != held_exports() or busy():
            print('builder active or changed, deferred', flush=True)
            return
        # builder start 可能按当前执行环境重建根盘。只对已存在的容器原位停启。
        disk = DISK.stat()
        before = shutil.disk_usage(CACHE).free
        subprocess.run(['container', 'stop', '--time', '30', 'buildkit'], check=True, timeout=60)
        for attempt in range(2):
            try:
                subprocess.run(['container', 'start', 'buildkit'], check=True, timeout=90)
                if not running():
                    raise RuntimeError('builder did not resume')
                break
            except (subprocess.SubprocessError, RuntimeError):
                if attempt:
                    raise
                time.sleep(1)
        if not os.path.samestat(disk, DISK.stat()):
            raise RuntimeError('builder root disk changed')
        remaining = held_exports(require_vm=True)
        # APFS 可能延后更新，空闲量还受并行任务和系统交换空间影响。
        delta = shutil.disk_usage(CACHE).free - before
        for _ in range(10):
            if delta >= sum(held.values()):
                break
            time.sleep(0.5)
            delta = shutil.disk_usage(CACHE).free - before
        print('builder export check', 'remaining', len(remaining), 'free_delta_bytes', delta, flush=True)
        if remaining:
            raise RuntimeError('unlinked builder exports remain')
        if delta <= 0:
            print('no net free space increase observed', flush=True)


if __name__ == '__main__':
    build(sys.argv[1:])
