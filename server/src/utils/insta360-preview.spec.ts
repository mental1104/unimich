import { mkdtemp, readFile, rm, stat, writeFile } from 'node:fs/promises';
import os from 'node:os';
import path from 'node:path';
import {
  inspectInsta360Preview,
  insta360Output,
  locateInsta360Preview,
  runInsta360Exporter,
  startInsta360Preview,
  type Insta360Preview,
} from 'src/utils/insta360-preview.js';

/** 使用真实文件系统和 OS 锁验证按需任务生命周期；生成器替身只模拟耗时和产物发布。 */
describe('Insta360 on-demand preview lifecycle', () => {
  let root: string;
  let worker: string;
  let preview: Insta360Preview;
  beforeEach(async () => {
    root = await mkdtemp(path.join(os.tmpdir(), 'insta360-preview-test-'));
    worker = path.join(root, 'worker.mjs');
    await writeFile(
      worker,
      String.raw`import fs from 'node:fs/promises';
      const [root,key]=process.argv.slice(2);
      await fs.writeFile(root+'/active.json',JSON.stringify({key,state:'processing'}));
      await fs.appendFile(root+'/runs','1'); process.stdout.write('STARTED\n');
      await new Promise(resolve=>setTimeout(resolve,700));
      await fs.writeFile(root+'/'+key+'.mp4','complete');`,
    );
    preview = { root, key: 'a'.repeat(64), input: path.join(root, 'source.insv') };
    await writeFile(preview.input, 'source');
  });
  afterEach(async () => {
    await rm(root, { recursive: true, force: true });
  });

  it('does not generate or create a cache directory when reading idle status', async () => {
    expect(await inspectInsta360Preview({ ...preview, root: path.join(root, 'unused') })).toBe('idle');
    await expect(stat(path.join(root, 'unused'))).rejects.toThrow();
  });

  it('coalesces concurrent playback requests and reuses the completed cache', async () => {
    expect(await Promise.all([startInsta360Preview(preview, worker), startInsta360Preview(preview, worker)])).toEqual([
      'processing',
      'processing',
    ]);
    await expect.poll(() => inspectInsta360Preview(preview)).toBe('ready');
    expect(await startInsta360Preview(preview, worker)).toBe('ready');
    expect(await readFile(path.join(root, 'runs'), 'utf8')).toBe('1');
    expect(await readFile(insta360Output(preview), 'utf8')).toBe('complete');
  });

  it('bounds resource use by rejecting another asset while a renderer is active', async () => {
    expect(await startInsta360Preview(preview, worker)).toBe('processing');
    expect(await startInsta360Preview({ ...preview, key: 'b'.repeat(64) }, worker)).toBe('busy');
    await expect.poll(() => inspectInsta360Preview(preview)).toBe('ready');
  });

  it('recovers an interrupted job after the OS releases its lock', async () => {
    await writeFile(path.join(root, 'active.json'), JSON.stringify({ key: preview.key, state: 'processing' }));
    expect(await inspectInsta360Preview(preview)).toBe('failed');
    expect(await startInsta360Preview(preview, worker)).toBe('processing');
    await expect.poll(() => inspectInsta360Preview(preview)).toBe('ready');
  });

  it('drains verbose native diagnostics without aborting a successful export', async () => {
    await expect(
      runInsta360Exporter(process.execPath, ['-e', "process.stderr.write('warning'.repeat(30000))"]),
    ).resolves.toBeUndefined();
  });

  it('invalidates the cache when the source changes', async () => {
    const first = await locateInsta360Preview('asset', preview.input);
    await writeFile(preview.input, 'changed source');
    const changed = await locateInsta360Preview('asset', preview.input);
    expect(changed.key).not.toBe(first.key);
  });
});
