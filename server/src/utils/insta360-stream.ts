import { execFile } from 'node:child_process';
import { randomUUID } from 'node:crypto';
import { mkdir, readFile, rename, rm, stat, utimes, writeFile } from 'node:fs/promises';
import path from 'node:path';
import { promisify } from 'node:util';
import {
  inspectInsta360Preview,
  reserveInsta360Cache,
  runInsta360Exporter,
  startInsta360Preview,
  type Insta360Preview,
  type Insta360PreviewState,
} from 'src/utils/insta360-preview.js';

const execute = promisify(execFile);
export const INSTA360_STREAM_VERSION = 'template-v2-qsv-vulkan-hls';
export const INSTA360_STREAM_FILE = /^(master\.m3u8|(?:low|medium|high)(?:\.m3u8|-\d{6}\.ts))$/;

/** 三档网络预算，均保留完整 2:1 球面，弱网降档不裁掉可拖拽的视角。 */
export const INSTA360_RENDITIONS = [
  { name: 'low', width: 480, height: 240, bitrate: 280_000, maximum: 330_000 },
  { name: 'medium', width: 960, height: 480, bitrate: 1_000_000, maximum: 1_200_000 },
  { name: 'high', width: 1920, height: 960, bitrate: 4_000_000, maximum: 5_000_000 },
] as const;

/** ready 表示已有可播放分片，complete 表示整段全部完成；不会把中断的部分缓存当成完成。 */
interface StreamMetadata {
  key: string;
  state: Insta360PreviewState;
  complete: boolean;
  durationSeconds?: number;
  startedAt: number;
  finishedAt?: number;
  /** 新版按窗口提交，manifest 是已原子发布的分片总数；旧完整缓存仍可读取。 */
  manifest?: number;
  generatedSeconds?: number;
  failures?: number;
}

/** 一条已验证的 HLS 分片记录；文件名由内部编码器生成。 */
interface StreamSegment {
  file: string;
  seconds: number;
  discontinuity: boolean;
}

/** @param preview 服务器构造的缓存身份。@returns 与旧 MP4 缓存分离的 HLS 目录。 */
export const insta360StreamDirectory = ({ root, key }: Insta360Preview) => path.join(root, `${key}.hls`);

/** @param file 内部状态路径。@param value 任务状态值。@returns 原子发布，不让 HTTP 读到半条记录。 */
async function publish(
  file: string,
  value: StreamMetadata | { key: string; state: Insta360PreviewState },
): Promise<void> {
  const temporary = `${file}.${randomUUID()}.tmp`;
  await writeFile(temporary, JSON.stringify(value), { mode: 0o600 });
  await rename(temporary, file);
}

/** @param preview 缓存身份。@returns 缺失或中断写入的记录返回 undefined。 */
async function metadata(preview: Insta360Preview): Promise<StreamMetadata | undefined> {
  try {
    return JSON.parse(await readFile(path.join(preview.root, `${preview.key}.stream.json`), 'utf8'));
  } catch {
    return undefined;
  }
}

/** @param preview 缓存身份。@returns 三档首段和清单都已原子发布时返回 true。 */
async function hasInitialSegments(preview: Insta360Preview): Promise<boolean> {
  const directory = insta360StreamDirectory(preview);
  const record = await metadata(preview);
  const manifests = record?.manifest ? path.join(directory, `.manifest-${record.manifest}`) : directory;
  const names = [
    path.join(manifests, 'master.m3u8'),
    ...INSTA360_RENDITIONS.flatMap((item) => [
      path.join(manifests, `${item.name}.m3u8`),
      path.join(directory, `${item.name}-000000.ts`),
    ]),
  ];
  const checks = await Promise.all(
    names.map((name) =>
      stat(name)
        .then((info) => info.size > 0)
        .catch(() => false),
    ),
  );
  return checks.every(Boolean);
}

/** @param preview 流式缓存身份。@returns 已提交窗口可独立播放，进程中断不会把未提交输出当成缓存。 */
export async function inspectInsta360Stream(preview: Insta360Preview): Promise<Insta360PreviewState> {
  const record = await metadata(preview);
  if ((record?.complete || record?.manifest) && (await hasInitialSegments(preview))) return 'ready';
  const job = await inspectInsta360Preview(preview);
  if (job === 'processing') return (await hasInitialSegments(preview)) ? 'ready' : 'processing';
  if (job === 'failed' || record?.state === 'failed') return 'failed';
  return 'idle';
}

/**
只有显式播放及其后续播放进度请求才能申请下一窗口；每批完成都释放共享 OS 锁。
@param preview 已授权原片身份。@param worker 独立窗口生成入口。@param positionSeconds 客户端实际播放位置，秒，必须非负且有限。
@returns 缓存可播、生成中或资源繁忙；已有窗口时繁忙不影响当前播放，下一次进度请求可重试。
*/
export async function startInsta360Stream(
  preview: Insta360Preview,
  worker: string,
  positionSeconds = 0,
): Promise<Insta360PreviewState | 'busy'> {
  if (!Number.isFinite(positionSeconds) || positionSeconds < 0) throw new Error('Invalid playback position');
  // 后台窗口失败后停止自动进度重试；用户重新点击的零起点请求仍可恢复已有检查点。
  const previous = await metadata(preview);
  if (positionSeconds > 0 && previous?.state === 'failed') return 'failed';
  /** @param item 当前原片身份。@returns 只在已有缓存不足前方十二秒时申请下一批，同片活动任务复用。 */
  const inspect = async (item: Insta360Preview): Promise<Insta360PreviewState> => {
    const record = await metadata(item);
    const state = await inspectInsta360Stream(item);
    if (record?.complete && state === 'ready') return 'ready';
    if ((record?.generatedSeconds ?? 0) >= positionSeconds + 12 && state === 'ready') return 'ready';
    if ((await inspectInsta360Preview(item)) === 'processing') return 'processing';
    return 'idle';
  };
  const state = await startInsta360Preview(preview, worker, inspect);
  return state === 'busy' && (await inspectInsta360Stream(preview)) === 'ready' ? 'ready' : state;
}

/** @param preview 已授权缓存。@param filename 已校验的清单名。@returns 同一个已提交批次的清单，保留旧完整缓存兼容。 */
export async function readInsta360StreamPlaylist(preview: Insta360Preview, filename: string): Promise<string> {
  if (!INSTA360_STREAM_FILE.test(filename) || !filename.endsWith('.m3u8')) throw new Error('Invalid stream playlist');
  const record = await metadata(preview);
  const directory = insta360StreamDirectory(preview);
  return readFile(path.join(directory, record?.manifest ? `.manifest-${record.manifest}` : '', filename), 'utf8');
}

/** @param text 内部编码器产生的清单。@returns 有界窗口内的分片记录，拒绝非本功能文件名及无效时长。 */
function segments(text: string): StreamSegment[] {
  const result: StreamSegment[] = [];
  let discontinuity = false;
  const lines = text.trim().split('\n');
  for (let index = 0; index < lines.length; index++) {
    if (lines[index] === '#EXT-X-DISCONTINUITY') discontinuity = true;
    if (!lines[index].startsWith('#EXTINF:')) continue;
    const seconds = Number(lines[index].slice(8).split(',', 1)[0]);
    const file = lines[++index];
    if (!/^(low|medium|high)-\d{6}\.ts$/.test(file) || !Number.isFinite(seconds) || seconds <= 0)
      throw new Error('Invalid HLS segment');
    result.push({ file, seconds, discontinuity });
    discontinuity = false;
  }
  return result;
}

/** @param preview 已授权身份。@returns 客户端状态，ready 无需等待整段完成。 */
export async function insta360StreamStatus(preview: Insta360Preview) {
  const record = await metadata(preview);
  return {
    state: await inspectInsta360Stream(preview),
    complete: record?.complete ?? false,
    durationSeconds: record?.durationSeconds,
  };
}

/**
构造硬解、GPU 模板拼接、多档硬编和渐进 HLS 参数，不接受用户提交的命令片段。
@param preview 原片身份。@param framesPerSegment 两秒分片对应的整数帧数。@param audio 是否有可映射音轨。
@param window 有界处理窗口；省略时保留旧整片参数，供既有调用兼容。
@returns FFmpeg 参数数组；分片和清单均用 temp_file 原子发布。
*/
export function insta360StreamArguments(
  preview: Insta360Preview,
  framesPerSegment: number,
  audio: boolean,
  window?: { start: number; seconds: number; segment: number; directory: string },
): string[] {
  const directory = window?.directory ?? insta360StreamDirectory(preview);
  const shader = path.join(directory, '.stitch.glsl');
  const device = process.env.IMMICH_FORK_INSTA360_RENDER_DEVICE || '/dev/dri/renderD128';
  const graph =
    '[0:v:0]scale_qsv=1280:1280:format=nv12,hwdownload,format=nv12[f];' +
    '[0:v:1]scale_qsv=1280:1280:format=nv12,hwdownload,format=nv12[b];' +
    `[f][b]hstack=inputs=2,libplacebo=w=1920:h=960:custom_shader_path=${shader}:` +
    'colorspace=bt709:color_primaries=bt709:color_trc=bt709:range=tv,format=nv12,split=3[high][m0][l0];' +
    '[m0]scale=960:480,format=nv12[medium];[l0]scale=480:240,format=nv12[low]';
  const args = [
    '-hide_banner',
    '-loglevel',
    'error',
    '-nostdin',
    '-init_hw_device',
    `qsv=qs:hw,child_device=${device}`,
    '-init_hw_device',
    'vulkan=vk:0',
    '-filter_hw_device',
    'vk',
    '-hwaccel',
    'qsv',
    '-hwaccel_output_format',
    'qsv',
    ...(window ? ['-ss', String(window.start)] : []),
    '-noautorotate',
    '-i',
    preview.input,
    '-filter_complex',
    graph,
    ...(window ? ['-t', String(window.seconds)] : []),
  ];
  for (const item of INSTA360_RENDITIONS) {
    args.push('-map', `[${item.name}]`);
    if (audio) args.push('-map', '0:a:0');
  }
  args.push(
    '-c:v',
    'h264_qsv',
    '-preset',
    'veryfast',
    '-look_ahead',
    '0',
    '-async_depth',
    '1',
    '-bf',
    '0',
    '-g',
    String(framesPerSegment),
  );
  for (const [index, item] of INSTA360_RENDITIONS.entries())
    args.push(
      `-b:v:${index}`,
      String(item.bitrate),
      `-maxrate:v:${index}`,
      String(item.maximum),
      `-bufsize:v:${index}`,
      String(item.maximum * 2),
    );
  if (audio) args.push('-c:a', 'aac', '-ac', '2', '-ar', '48000', '-b:a', '48k');
  args.push(
    '-map_metadata',
    '-1',
    '-map_chapters',
    '-1',
    // GPU 滤镜启动时音频可能先到；禁用按时间差提前冲刷，避免首分片包含整段音频。
    '-max_interleave_delta',
    '0',
    '-f',
    'hls',
    '-hls_time',
    '2',
    '-hls_list_size',
    '0',
    '-hls_playlist_type',
    'event',
    '-hls_flags',
    'independent_segments+temp_file',
    ...(window ? ['-start_number', String(window.segment)] : []),
    '-hls_segment_filename',
    path.join(directory, '%v-%06d.ts'),
    '-master_pl_name',
    'master.m3u8',
    '-var_stream_map',
    INSTA360_RENDITIONS.map((item, index) => `v:${index}${audio ? `,a:${index}` : ''},name:${item.name}`).join(' '),
    path.join(directory, '%v.m3u8'),
  );
  return args;
}

/**
在共享 OS 锁内生成约十二秒窗口，然后释放资源；无人继续请求时不生成余下整片。
@param preview 原片及缓存身份。@returns 原子提交一批清单与分片；只有到达原片末尾才发布 complete。
*/
export async function renderInsta360Stream(preview: Insta360Preview): Promise<void> {
  const { root, key, input } = preview;
  const directory = insta360StreamDirectory(preview);
  const existing = await metadata(preview);
  if (existing?.complete && (await hasInitialSegments(preview))) {
    process.stdout.write('CACHED\n');
    return;
  }
  // 已提交批次不会被重试删除；工作目录和未提交文件不会出现在任何公开清单中。
  if (!existing?.manifest) await rm(directory, { recursive: true, force: true });
  const record: StreamMetadata = existing?.manifest
    ? { ...existing, state: 'processing' }
    : { key, state: 'processing', complete: false, startedAt: Date.now(), failures: existing?.failures ?? 0 };
  const staging = path.join(directory, '.batch');
  await publish(path.join(root, 'active.json'), { key, state: 'processing' });
  await publish(path.join(root, `${key}.stream.json`), record);
  process.stdout.write('STARTED\n');
  try {
    await reserveInsta360Cache(root);
    await mkdir(directory, { recursive: true });
    await rm(staging, { recursive: true, force: true });
    await mkdir(staging);
    await writeFile(path.join(directory, '.access'), '');
    const probe = await execute(
      'ffprobe',
      [
        '-v',
        'error',
        '-show_entries',
        'format=duration:stream=codec_type,width,height,avg_frame_rate,start_time',
        '-of',
        'json',
        input,
      ],
      { timeout: 60_000, maxBuffer: 65_536 },
    );
    const data = JSON.parse(probe.stdout) as {
      format: { duration: string };
      streams: {
        codec_type: string;
        width?: number;
        height?: number;
        avg_frame_rate?: string;
        start_time?: string;
      }[];
    };
    const video = data.streams.filter((item) => item.codec_type === 'video');
    if (
      video.length !== 2 ||
      !video[0].width ||
      video.some((item) => item.width !== item.height || item.width !== video[0].width)
    )
      throw new Error('Unsupported INSV layout');
    const [numerator, denominator] = (video[0].avg_frame_rate ?? '').split('/').map(Number);
    const fps = numerator / denominator;
    const [backNumerator, backDenominator] = (video[1].avg_frame_rate ?? '').split('/').map(Number);
    const backFps = backNumerator / backDenominator;
    const starts = video.map((item) => Number(item.start_time));
    if (
      !Number.isFinite(fps) ||
      fps <= 0 ||
      !Number.isFinite(backFps) ||
      Math.abs(fps - backFps) > 0.001 ||
      starts.some((start) => !Number.isFinite(start)) ||
      Math.abs(starts[0] - starts[1]) > 0.25 / fps
    )
      throw new Error('Unsupported stream timestamps');
    record.durationSeconds = Number(data.format.duration);
    if (!Number.isFinite(record.durationSeconds) || record.durationSeconds <= 0) throw new Error('Missing duration');
    await publish(path.join(root, `${key}.stream.json`), record);
    const sdk = process.env.IMMICH_FORK_INSTA360_SDK_DIR || '/opt/insta360';
    await runInsta360Exporter(path.join(sdk, 'lib/ld-linux-x86-64.so.2'), [
      '--library-path',
      path.join(sdk, 'lib'),
      path.join(sdk, 'bin/insta360-export'),
      '--shader',
      input,
      path.join(staging, '.stitch.glsl'),
      '1920',
      '960',
    ]);
    const start = record.generatedSeconds ?? 0;
    const windowSeconds = Math.min((Math.round(fps * 2) * 6) / fps, record.durationSeconds - start);
    if (windowSeconds <= 0) throw new Error('Invalid stream window');
    await runInsta360Exporter(
      'ffmpeg',
      insta360StreamArguments(
        preview,
        Math.round(fps * 2),
        data.streams.some((item) => item.codec_type === 'audio'),
        { start, seconds: windowSeconds, segment: record.manifest ?? 0, directory: staging },
      ),
    );
    const batches = await Promise.all(
      INSTA360_RENDITIONS.map(async (item) => {
        const text = await readFile(path.join(staging, `${item.name}.m3u8`), 'utf8');
        const added = segments(text);
        const previous = record.manifest
          ? segments(await readInsta360StreamPlaylist(preview, `${item.name}.m3u8`))
          : [];
        const seconds = added.reduce((sum, segment) => sum + segment.seconds, 0);
        if (
          !text.includes('#EXT-X-ENDLIST') ||
          added.length === 0 ||
          Math.abs(seconds - windowSeconds) > Math.max(0.25, 2 / fps)
        )
          throw new Error('Incomplete HLS window');
        for (const segment of added) {
          const file = await stat(path.join(staging, segment.file));
          if (file.size === 0) throw new Error('Empty HLS segment');
        }
        if (previous.length !== (record.manifest ?? 0)) throw new Error('Invalid HLS checkpoint');
        if (previous.length > 0) added[0].discontinuity = true;
        return { name: item.name, added, all: [...previous, ...added], seconds };
      }),
    );
    if (
      batches.some(
        (batch) => batch.all.length !== batches[0].all.length || Math.abs(batch.seconds - batches[0].seconds) > 1 / fps,
      )
    )
      throw new Error('Unaligned HLS windows');
    const generated = start + batches[0].seconds;
    const complete = Math.abs(generated - record.durationSeconds) <= Math.max(0.05, 1 / fps);
    const manifest = batches[0].all.length;
    const manifestDirectory = path.join(directory, `.manifest-${manifest}`);
    await mkdir(manifestDirectory, { recursive: true });
    for (const batch of batches) {
      for (const segment of batch.added)
        await rename(path.join(staging, segment.file), path.join(directory, segment.file));
      const playlist = [
        '#EXTM3U',
        '#EXT-X-VERSION:3',
        `#EXT-X-TARGETDURATION:${Math.ceil(Math.max(...batch.all.map((segment) => segment.seconds)))}`,
        '#EXT-X-MEDIA-SEQUENCE:0',
        '#EXT-X-PLAYLIST-TYPE:EVENT',
        '#EXT-X-INDEPENDENT-SEGMENTS',
        ...batch.all.flatMap((segment) => [
          ...(segment.discontinuity ? ['#EXT-X-DISCONTINUITY'] : []),
          `#EXTINF:${segment.seconds.toFixed(6)},`,
          segment.file,
        ]),
        ...(complete ? ['#EXT-X-ENDLIST'] : []),
        '',
      ].join('\n');
      await writeFile(path.join(manifestDirectory, `${batch.name}.m3u8`), playlist);
    }
    await writeFile(path.join(manifestDirectory, 'master.m3u8'), await readFile(path.join(staging, 'master.m3u8')));
    // metadata 是唯一发布点：此前三档清单和对应文件全部就绪，崩溃重试只覆盖未公开的新编号。
    record.state = 'ready';
    record.manifest = manifest;
    record.generatedSeconds = generated;
    record.complete = complete;
    record.failures = 0;
    record.finishedAt = Date.now();
    await publish(path.join(root, `${key}.stream.json`), record);
    await publish(path.join(root, `${key}.json`), { key, state: 'ready' });
    await publish(path.join(root, 'active.json'), { key, state: 'ready' });
    await rm(staging, { recursive: true, force: true });
  } catch (error) {
    record.state = 'failed';
    record.finishedAt = Date.now();
    record.failures = (record.failures ?? 0) + 1;
    await publish(path.join(root, `${key}.stream.json`), record);
    await publish(path.join(root, `${key}.json`), { key, state: 'failed' });
    await publish(path.join(root, 'active.json'), { key, state: 'failed' });
    const message = error instanceof Error ? error.message : 'Stream failed';
    await writeFile(
      path.join(root, `${key}.stream-error.txt`),
      message.replaceAll(input, '[input]').replaceAll(directory, '[cache]'),
      { mode: 0o600 },
    );
    throw error;
  }
}

/** @param preview 已授权缓存。@param filename 固定格式的清单或 TS 名。@returns 受限路径，不允许目录穿越。 */
export function insta360StreamFile(preview: Insta360Preview, filename: string): string {
  if (!INSTA360_STREAM_FILE.test(filename)) throw new Error('Invalid stream file');
  return path.join(insta360StreamDirectory(preview), filename);
}

/** @param preview 已授权流缓存。@returns 更新本功能的保留时间，不改原片。 */
export async function touchInsta360Stream(preview: Insta360Preview): Promise<void> {
  const now = new Date();
  await utimes(path.join(insta360StreamDirectory(preview), '.access'), now, now);
}
