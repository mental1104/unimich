/** 验证运行库去重只影响同目录同内容 ELF 别名，且不改变读取内容或原有链接。 */
import test from 'node:test';
import assert from 'node:assert/strict';
import fs from 'node:fs';
import os from 'node:os';
import path from 'node:path';
import {optimizeSharedLibraries} from './optimize-api-runtime.mjs';

/** exercise 在本轮专属临时目录准备真假共享库及跨目录/权限反例，完成后只回收该目录。 */
function exercise() {
  const root = fs.mkdtempSync(path.join(os.tmpdir(), 'unimich-libraries-'));
  try {
    const bytes = Buffer.concat([Buffer.from([127, 69, 76, 70]), Buffer.from('public fixture 1970')]);
    for (const name of ['liba.so', 'liba.so.1', 'liba.so.1.2', 'libmode.so', 'program']) {
      fs.writeFileSync(path.join(root, name), bytes);
      // NAS 的父目录 ACL 可能覆盖创建模式；显式 chmod 使权限反例不依赖宿主 ACL。
      fs.chmodSync(path.join(root, name), name === 'libmode.so' ? 0o600 : 0o644);
    }
    fs.writeFileSync(path.join(root, 'libdifferent.so'), Buffer.concat([bytes, Buffer.from('different')]));
    fs.writeFileSync(path.join(root, 'libtext.so'), 'ordinary text');
    fs.writeFileSync(path.join(root, 'LICENSE'), bytes);
    fs.mkdirSync(path.join(root, 'separate'));
    fs.writeFileSync(path.join(root, 'separate/liba.so'), bytes);
    fs.symlinkSync('liba.so.1.2', path.join(root, 'libexisting.so'));
    const changes = optimizeSharedLibraries(root);
    assert.equal(changes.length, 2);
    assert.equal(changes.reduce((sum, item) => sum + item.savedBytes, 0), bytes.length * 2);
    for (const name of ['liba.so', 'liba.so.1']) {
      assert.equal(fs.readlinkSync(path.join(root, name)), 'liba.so.1.2');
      assert.deepEqual(fs.readFileSync(path.join(root, name)), bytes);
    }
    for (const name of ['libmode.so', 'program', 'LICENSE', 'libdifferent.so', 'libtext.so', 'separate/liba.so']) assert(fs.lstatSync(path.join(root, name)).isFile());
    assert.equal(fs.readlinkSync(path.join(root, 'libexisting.so')), 'liba.so.1.2');
    assert.deepEqual(optimizeSharedLibraries(root), []);
  } finally { fs.rmSync(root, {recursive: true, force: true}); }
}

test('ELF aliases preserve bytes, permissions, directory scope and existing links', exercise);
