import assert from 'node:assert/strict';
import { execFileSync } from 'node:child_process';
import { createHash } from 'node:crypto';
import fs from 'node:fs';
import path from 'node:path';

// 固定 Linux amd64 发布包，支持离线复用同一份已校验归档。
export function prepareExiv2(root) {
  const version = '0.28.9';
  const url = `https://github.com/Exiv2/exiv2/releases/download/v${version}/exiv2-${version}-Linux-x86_64.tar.gz`;
  const archive = process.env.UNIMICH_EXIV2_ARCHIVE
    ? fs.readFileSync(process.env.UNIMICH_EXIV2_ARCHIVE)
    : execFileSync('curl', ['-fsSL', '--max-time', '120', url], { maxBuffer: 64 << 20 });
  assert.equal(createHash('sha256').update(archive).digest('hex'), '78f2b5493a04fd6ce064562578c373a474a13c7ec1f4f7d143f7e914b8efab6b');
  const temp = fs.mkdtempSync(path.join(root, '.exiv2-'));
  try {
    execFileSync('tar', ['-xzf', '-', '-C', temp, '--strip-components', '1'], { input: archive });
    for (const [src, dest] of [['bin/exiv2', 'bin/exiv2'], ['lib/libexiv2.so.28', 'lib/libexiv2.so.28'], ['COPYING', 'share/doc/exiv2/COPYING']]) {
      const target = path.join(root, 'usr/local', dest);
      fs.mkdirSync(path.dirname(target), { recursive: true, mode: 0o755 });
      fs.copyFileSync(path.join(temp, src), target);
      fs.chmodSync(target, src === 'bin/exiv2' ? 0o755 : 0o644);
    }
  } finally {
    fs.rmSync(temp, { recursive: true });
  }
}
