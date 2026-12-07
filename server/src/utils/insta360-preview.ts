import { execFile, spawn } from 'node:child_process';
import { createHash, randomUUID } from 'node:crypto';
import { mkdir, readFile, readdir, rename, rm, stat, statfs, unlink, utimes, writeFile } from 'node:fs/promises';
import path from 'node:path';
import { promisify } from 'node:util';

const execute = promisify(execFile);
export const INSTA360_PREVIEW_VERSION = 'template-v1-1920x960';

/** 按源文件指纹寻址的私有预览；状态查询不会启动子进程拼接。 */
export interface Insta360Preview {
  root: string;
  key: string;
  input: string;
}

/** 可恢复的按需生成状态；失败不回退到单路鱼眼。 */
export type Insta360PreviewState = 'idle' | 'processing' | 'ready' | 'failed';

/** @returns 管理员可配置的缓存目录，默认位于持久化 data 卷。 */
export const insta360CacheRoot = () => process.env.IMMICH_FORK_INSTA360_CACHE_DIR || '/data/insta360-preview';

/** @param id 已授权资产 UUID。@param input 原片路径。@param version 输出格式与算法版本。@returns 随原片及版本失效的缓存身份。 */
export async function locateInsta360Preview(
  id: string,
  input: string,
  version = INSTA360_PREVIEW_VERSION,
): Promise<Insta360Preview> {
  const source = await stat(input);
  const key = createHash('sha256')
    .update(JSON.stringify([id, input, source.size, source.mtimeMs, version]))
    .digest('hex');
  return { root: insta360CacheRoot(), key, input };
}

/** @param preview 已验证的缓存身份。@returns 只由服务器指纹生成的输出路径。 */
export const insta360Output = ({ root, key }: Insta360Preview) => path.join(root, `${key}.mp4`);

/** @param file 内部状态文件。@returns 缺失或中断写入时返回 undefined，不暴露解析错误。 */
async function readState(file: string): Promise<{ key: string; state: Insta360PreviewState } | undefined> {
  try {
    return JSON.parse(await readFile(file, 'utf8'));
  } catch {
    return undefined;
  }
}

/** @param preview 缓存身份。@returns 当前状态；flock 的持锁进程退出后，陈旧 processing 状态允许重试。 */
export async function inspectInsta360Preview(preview: Insta360Preview): Promise<Insta360PreviewState> {
  try {
    const output = await stat(insta360Output(preview));
    if (output.size > 0) return 'ready';
  } catch {
    /* 没有完整输出时才查询临时任务。 */
  }
  const active = await readState(path.join(preview.root, 'active.json'));
  if (active?.key === preview.key && active.state === 'processing') {
    try {
      await execute('flock', ['-n', '-E', '75', path.join(preview.root, 'render.lock'), 'true'], { timeout: 2000 });
    } catch (error) {
      if ((error as { code?: number }).code === 75) return 'processing';
      throw error;
    }
    return 'failed';
  }
  const previous = await readState(path.join(preview.root, `${preview.key}.json`));
  return previous?.state === 'failed' ? 'failed' : 'idle';
}

/**
仅由显式播放请求调用；flock 将多 API worker 的生成限制为一个，同片请求复用已有任务。
@param preview 已授权缓存身份。@param worker 编译后的独立生成入口。@param inspect 当前格式的只读状态检查器。
@returns 任务已启动或缓存命中；其他视频占用生成器时返回 busy，调用方可重试。
*/
export async function startInsta360Preview(
  preview: Insta360Preview,
  worker: string,
  inspect = inspectInsta360Preview,
): Promise<Insta360PreviewState | 'busy'> {
  const state = await inspect(preview);
  if (state === 'ready' || state === 'processing') return state;
  await mkdir(preview.root, { recursive: true });
  return new Promise((resolve, reject) => {
    const child = spawn(
      'flock',
      [
        '-n',
        '-E',
        '75',
        path.join(preview.root, 'render.lock'),
        process.execPath,
        worker,
        preview.root,
        preview.key,
        preview.input,
      ],
      { stdio: ['ignore', 'pipe', 'pipe'] },
    );
    // 管道持续排空，但不把原片路径、EXIF 或底层 FFmpeg 诊断发送给客户端。
    let output = '';
    let settled = false;
    /** @param result 启动确认状态。@param error 可选失败原因；每次请求只完成一次确认。 */
    const finish = (result: Insta360PreviewState | 'busy', error?: Error) => {
      if (settled) return;
      settled = true;
      clearTimeout(timer);
      if (error) reject(error);
      else resolve(result);
    };
    const timer = setTimeout(() => finish('failed', new Error('Preview worker did not start')), 15_000);
    child.stdout.on('data', (data: Buffer) => {
      output = (output + data.toString()).slice(-1024);
      if (output.includes('STARTED')) finish('processing');
      else if (output.includes('CACHED')) finish('ready');
    });
    child.stderr.resume();
    child.once('error', (error) => finish('failed', error));
    /** @param code 子进程退出码；已确认启动后的结果由只读状态接口查询。 */
    const closed = async (code: number | null): Promise<void> => {
      if (settled) return;
      if (code === 75) {
        // 持锁到发布状态的短暂窗口内，有界重查同片任务。
        for (let attempt = 0; attempt < 10; attempt++) {
          const current = await inspect(preview).catch(() => 'failed' as const);
          if (current === 'ready' || current === 'processing') {
            finish(current);
            return;
          }
          await new Promise((done) => setTimeout(done, 25));
        }
        finish('busy');
      } else if (code === 0) finish('ready');
      else finish('failed', new Error('Preview worker failed'));
    };
    child.once('close', (code) => {
      void closed(code).catch(() => finish('failed', new Error('Preview state unavailable')));
    });
  });
}

/** @param file 状态文件路径。@param value 内部状态值。@returns 原子发布 JSON，不让轮询读到半条记录。 */
async function writeState(file: string, value: { key: string; state: Insta360PreviewState }): Promise<void> {
  const temporary = `${file}.${randomUUID()}.tmp`;
  await writeFile(temporary, JSON.stringify(value), { mode: 0o600 });
  await rename(temporary, file);
}

/**
在全局生成锁内维护 MP4 与 HLS 的共同缓存预算，不回收其他目录或正在生成的文件。
@param root 当前功能的私有缓存根目录。@returns 空间允许时返回，否则拒绝启动新生成。
*/
export async function reserveInsta360Cache(root: string): Promise<void> {
  let retainedBytes = 0;
  for (const entry of await readdir(root, { withFileTypes: true })) {
    const file = path.join(root, entry.name);
    if (entry.isFile() && /^[a-f0-9]{64}(\.[a-f0-9-]+\.partial)?\.mp4$/.test(entry.name)) {
      const info = await stat(file);
      if (entry.name.includes('.partial.') || Date.now() - info.atimeMs > 7 * 24 * 3_600_000) await unlink(file);
      else retainedBytes += info.size;
    } else if (entry.isDirectory() && /^[a-f0-9]{64}\.hls$/.test(entry.name)) {
      const access = await stat(path.join(file, '.access')).catch(() => stat(file));
      if (Date.now() - access.mtimeMs > 7 * 24 * 3_600_000) {
        await rm(file, { recursive: true, force: true });
        continue;
      }
      for (const child of await readdir(file, { withFileTypes: true })) {
        // 按需流的已提交清单按代保存，体积同样计入共同缓存预算。
        if (child.isDirectory() && /^\.manifest-\d+$/.test(child.name)) {
          const manifests = path.join(file, child.name);
          for (const name of await readdir(manifests)) {
            const info = await stat(path.join(manifests, name));
            retainedBytes += info.size;
          }
          continue;
        }
        if (!child.isFile()) {
          continue;
        }

        const info = await stat(path.join(file, child.name));
        retainedBytes += info.size;
      }
    }
  }
  const disk = await statfs(root);
  if (disk.bavail * disk.bsize < 2 * 1024 ** 3 || retainedBytes > 20 * 1024 ** 3)
    throw new Error('Preview storage full');
}

/**
在全局 OS 锁内执行；不触碰原片和数据库，只有完整且可探测的文件才原子进入缓存。
@param preview 服务器构造的源文件与缓存身份。@returns 生成完成；失败记录状态并删除本次半成品。
*/
export async function renderInsta360Preview(preview: Insta360Preview): Promise<void> {
  const { root, key, input } = preview;
  const output = insta360Output(preview),
    partial = path.join(root, `${key}.${randomUUID()}.partial.mp4`);
  if (
    await stat(output)
      .then((value) => value.size > 0)
      .catch(() => false)
  ) {
    process.stdout.write('CACHED\n');
    return;
  }
  await writeState(path.join(root, 'active.json'), { key, state: 'processing' });
  process.stdout.write('STARTED\n');
  let stage = 'storage';
  try {
    // 只回收本功能的七天未访问缓存和上次进程中断的半成品；生成串行，其他任务没有在写的半成品。
    await reserveInsta360Cache(root);
    stage = 'probe';
    const probe = await execute(
      'ffprobe',
      ['-v', 'error', '-show_entries', 'format=duration:stream=codec_type,width,height', '-of', 'json', input],
      { timeout: 60_000, maxBuffer: 65_536 },
    );
    const metadata = JSON.parse(probe.stdout) as {
      format: { duration?: string };
      streams: { codec_type: string; width?: number; height?: number }[];
    };
    const tracks = metadata.streams.filter((stream) => stream.codec_type === 'video');
    const seconds = Number(metadata.format.duration);
    if (
      !Number.isFinite(seconds) ||
      seconds <= 0 ||
      tracks.length !== 2 ||
      !tracks[0].width ||
      tracks.some((stream) => stream.width !== tracks[0].width || stream.height !== stream.width)
    )
      throw new Error('Unsupported INSV layout');
    // SDK 隔离自己的动态库与加载器，避免覆盖正式服务的 FFmpeg、QSV 或系统 libc。
    const sdk = process.env.IMMICH_FORK_INSTA360_SDK_DIR || '/opt/insta360';
    stage = 'stitch';
    await runInsta360Exporter(path.join(sdk, 'lib/ld-linux-x86-64.so.2'), [
      '--library-path',
      path.join(sdk, 'lib'),
      path.join(sdk, 'bin/insta360-export'),
      input,
      partial,
      '1920',
      '960',
      String(seconds + 1),
    ]);
    stage = 'verify';
    const verify = await execute(
      'ffprobe',
      [
        '-v',
        'error',
        '-select_streams',
        'v:0',
        '-show_entries',
        'stream=width,height:format=duration',
        '-of',
        'json',
        partial,
      ],
      { timeout: 30_000, maxBuffer: 65_536 },
    );
    const rendered = JSON.parse(verify.stdout) as {
      streams: { width: number; height: number }[];
      format: { duration: string };
    };
    if (
      rendered.streams[0]?.width !== 1920 ||
      rendered.streams[0]?.height !== 960 ||
      !Number.isFinite(Number(rendered.format.duration)) ||
      Math.abs(Number(rendered.format.duration) - seconds) > 0.25
    )
      throw new Error('Incomplete panorama output');
    const remaining = await statfs(root);
    if (remaining.bavail * remaining.bsize < 1024 ** 3) throw new Error('Preview storage full');
    await rename(partial, output);
    await writeState(path.join(root, `${key}.json`), { key, state: 'ready' });
    await writeState(path.join(root, 'active.json'), { key, state: 'ready' });
  } catch (error) {
    const failure = error as { code?: number; signal?: string; killed?: boolean; message?: string };
    // 记录阶段及进程结果，原片和输出路径脱敏；诊断文件不经 HTTP 暴露。
    await writeFile(
      path.join(root, key + '.error.json'),
      JSON.stringify({
        stage,
        code: failure.code,
        signal: failure.signal,
        killed: failure.killed,
        message: failure.message?.replaceAll(input, '[input]').replaceAll(partial, '[output]'),
      }),
      { mode: 0o600 },
    );
    await unlink(partial).catch(() => {});
    await writeState(path.join(root, `${key}.json`), { key, state: 'failed' });
    await writeState(path.join(root, 'active.json'), { key, state: 'failed' });
    throw error;
  }
}

/**
运行原生媒体进程并持续排空诊断，适用于独立 SDK 导出和流式 FFmpeg 分片。
@param executable 已知的媒体程序路径。@param args 服务器构造的参数数组，不经过 shell。
@returns 完成导出；失败只保留最后 4096 字节诊断，六小时后终止当前子进程。
*/
export async function runInsta360Exporter(executable: string, args: string[]): Promise<void> {
  return new Promise((resolve, reject) => {
    const child = spawn(executable, args, { stdio: ['ignore', 'ignore', 'pipe'] });
    let diagnostic = '';
    const timeout = setTimeout(() => child.kill('SIGKILL'), 6 * 3_600_000);
    child.stderr.on('data', (chunk: Buffer) => {
      diagnostic = (diagnostic + chunk.toString()).slice(-4096);
    });
    child.once('error', (error) => {
      clearTimeout(timeout);
      reject(error);
    });
    child.once('close', (code, signal) => {
      clearTimeout(timeout);
      if (code === 0) resolve();
      else reject(new Error(`SDK export failed code=${code} signal=${signal}: ${diagnostic}`));
    });
  });
}

/** @param preview 已授权且 ready 的缓存。@returns 刷新缓存保留时间；不改变原片时间戳。 */
export async function touchInsta360Preview(preview: Insta360Preview): Promise<void> {
  const now = new Date();
  const output = insta360Output(preview);
  // 保留 mtime，使多次 Range 请求的 ETag/Last-Modified 不因缓存续期而改变。
  const info = await stat(output);
  await utimes(output, now, info.mtime);
}
