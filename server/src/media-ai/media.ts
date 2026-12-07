import { execFile } from 'node:child_process';
import { createHash } from 'node:crypto';
import { createReadStream } from 'node:fs';
import { stat, writeFile } from 'node:fs/promises';
import path from 'node:path';
import { promisify } from 'node:util';
import sharp, { type Region } from 'sharp';
import { AssetFileType } from 'src/enum.js';
import {
  AnalysisError,
  type AnalysisManifest,
  type InputFrame,
  type SegmentInput,
  type VideoReview,
} from 'src/media-ai/contract.js';
import type { MediaAiRepository, MediaAsset } from 'src/media-ai/repository.js';
import type { MediaRepository } from 'src/repositories/media.repository.js';
import { mimeTypes } from 'src/utils/mime-types.js';

const execute = promisify(execFile);
const maxVideoFrames = 16;
const maxSceneScanDurationMs = 180_000;
const sceneScanTimeoutMs = 45_000;

type PictureSource = Exclude<InputFrame['source'], 'video-frame'>;

/** 从原视频解码的 JPEG 及播放器时间，用完即写入临时目录。 */
interface DecodedVideoFrame {
  data: Buffer;
  info: { width: number; height: number };
  timestampMs: number;
}

/** 已保存在临时目录的帧，留存时间和证据以便补帧后重新按时间编号。 */
interface SavedVideoFrame {
  path: string;
  frame: InputFrame & { timestampMs: number };
}

/** 同一片段内缺少观察点的一段时间，不代表新的镜头边界。 */
interface VideoEvidenceGap {
  segmentIndex: number;
  startMs: number;
  endMs: number;
}

/** 供模型使用的图像路径及对应实际输入清单。 */
export interface PreparedMedia {
  images: string[];
  manifest: AnalysisManifest;
  /** 仅供后台诊断，不进入实际模型输入或指纹。 */
  sceneScan?: { outcome: SceneScanOutcome; elapsedMs: number };
}

/** 镜头检测结果，只含稳定分类，不包含子进程报错或媒体身份。 */
type SceneScanOutcome = 'completed' | 'duration_limit' | 'timeout' | 'output_limit' | 'process_error';

/**
从原有镜头检测命令收集切点及失败分类，等距抽帧由调用方决定。
@param originalPath 待检测的视频原路径，不能出现在诊断里。
@param durationMs 画面播放时长，超过上限不启动检测进程。
@param signal 工作停止信号。取消必须中断，不算等距回退。
@param timeoutMs 进程检测预算，单位毫秒；默认沿用在跑配置。
@param decodeThreads 镜头扫描的软件解码线程数；输出过滤器和实际取帧线程不变。
@returns 画面切点和一个不含素材身份的运行诊断。进程范围外的失败不改变抽帧策略。
*/
export async function scanVideoScenes(
  originalPath: string,
  durationMs: number,
  signal: AbortSignal,
  timeoutMs = sceneScanTimeoutMs,
  decodeThreads: 1 | 2 = 1,
): Promise<{ cuts: number[]; outcome: SceneScanOutcome; elapsedMs: number }> {
  if (signal.aborted) throw new AnalysisError('interrupted');
  if (durationMs > maxSceneScanDurationMs) return { cuts: [], outcome: 'duration_limit', elapsedMs: 0 };
  const start = performance.now();
  const scan = execute(
    'ffmpeg',
    [
      '-nostdin',
      '-hide_banner',
      '-loglevel',
      'info',
      '-threads',
      String(decodeThreads),
      '-filter_threads',
      '1',
      '-i',
      originalPath,
      '-map',
      '0:v:0',
      '-an',
      '-sn',
      '-vf',
      "fps=3,scale=256:-2,select='gt(scene,0.30)',showinfo",
      '-f',
      'null',
      '-',
    ],
    { maxBuffer: 800_000, signal },
  );
  let timedOut = false;
  // FFmpeg 可处理 SIGTERM 后以普通退出码结束；只有本地计时器能可靠记录超时原因。
  const timer = setTimeout(() => {
    timedOut = scan.child.kill('SIGTERM');
  }, timeoutMs);
  try {
    const { stderr } = await scan;
    if (timedOut) return { cuts: [], outcome: 'timeout', elapsedMs: Math.round(performance.now() - start) };
    const cuts = stderr
      .matchAll(/pts_time:([\d.]+)/g)
      .map((match) => Math.round(Number(match[1]) * 1000))
      .toArray();
    return { cuts, outcome: 'completed', elapsedMs: Math.round(performance.now() - start) };
  } catch (error) {
    if (signal.aborted) throw new AnalysisError('interrupted');
    const failure = error as { code?: string } | null;
    let outcome: SceneScanOutcome = 'process_error';
    if (timedOut) outcome = 'timeout';
    else if (failure?.code === 'ERR_CHILD_PROCESS_STDIO_MAXBUFFER') outcome = 'output_limit';
    return { cuts: [], outcome, elapsedMs: Math.round(performance.now() - start) };
  } finally {
    clearTimeout(timer);
  }
}

/** 原片身份和抽样解码期间需保持的文件属性。 */
export interface MediaIdentity {
  sourceChecksum: string;
  fileStamp: string | null;
}

/**
检查文件元数据以识别处理期间的替换。文件离线时可使用有已知校验和的预览。
@param filename 源文件路径，生命周期由 Immich 管理。
@returns 设备、inode、长度、修改时间组合；不可用为空。
*/
async function fileStamp(filename: string): Promise<string | null> {
  const info = await stat(filename, { bigint: true }).catch(() => null);
  return info?.isFile() ? [info.dev, info.ino, info.size, info.mtimeNs, info.ctimeNs].join(':') : null;
}

/**
复用可信内容 checksum；旧版路径哈希条目读取原片逐块求内容哈希。
@param asset 当前目录资产记录。
@param signal 停止信号，取消时流式读取会中止。
@returns 已知内容身份及本地文件代次。
*/
export async function mediaIdentity(asset: MediaAsset, signal: AbortSignal): Promise<MediaIdentity> {
  const stamp = await fileStamp(asset.originalPath);
  if (asset.sourceChecksum) return { sourceChecksum: 'sha1:' + asset.sourceChecksum, fileStamp: stamp };
  if (!stamp) throw new AnalysisError('media_unavailable');
  const hash = createHash('sha256');
  for await (const bytes of createReadStream(asset.originalPath, { signal })) hash.update(bytes);
  if ((await fileStamp(asset.originalPath)) !== stamp) throw new AnalysisError('source_changed');
  return { sourceChecksum: 'sha256:' + hash.digest('hex'), fileStamp: stamp };
}

/**
@param asset 模型输入对应的源资产。
@param identity 开始采样时的文件代次。
@returns 当前原片与起始文件代次是否相同。
*/
export async function sourceUnchanged(asset: MediaAsset, identity: Pick<MediaIdentity, 'fileStamp'>): Promise<boolean> {
  return (await fileStamp(asset.originalPath)) === identity.fileStamp;
}

/**
同一次串行读取获得目录匹配用 SHA-1 与独立确认用 SHA-256，不调用解码器。
@param asset 当前目录指向的物理原片；调用方负责排除逻辑备份文件。
@param signal 取消时中止流读取。
@returns 原片摘要、长度与供发布前再次核对的文件代次。
*/
export async function originalChecksums(asset: MediaAsset, signal: AbortSignal) {
  const stamp = await fileStamp(asset.originalPath);
  if (!stamp) throw new AnalysisError('media_unavailable');
  const sha1 = createHash('sha1');
  const sha256 = createHash('sha256');
  let bytes = 0;
  try {
    for await (const chunk of createReadStream(asset.originalPath, { signal })) {
      sha1.update(chunk);
      sha256.update(chunk);
      bytes += chunk.length;
    }
  } catch {
    signal.throwIfAborted();
    throw new AnalysisError('media_unavailable');
  }
  if ((await fileStamp(asset.originalPath)) !== stamp) throw new AnalysisError('source_changed');
  return { sha1: sha1.digest('hex'), sha256: sha256.digest('hex'), bytes, fileStamp: stamp };
}

/** 从原片、内嵌预览或 Immich 衍生预览准备独立的视觉输入。 */
export class MediaSampler {
  /**
  @param catalog 用来读取未编辑预览文件路径的目录仓库。
  @param media Immich 已有 RAW 提取器。
  @param hevcSceneThreads 对已验证像素格式的 10 位 HEVC 使用多少个镜头扫描线程，默认单线程。
  */
  constructor(
    private readonly catalog: MediaAiRepository,
    private readonly media: MediaRepository,
    private readonly hevcSceneThreads: 1 | 2 = 1,
  ) {}

  /**
  @param asset 待评审图像。
  @param directory 私有临时目录，释放由调用者负责。
  @param detail 是否附加中心区域的像素级裁切；组内对比只使用整图。
  @returns 包含整幅画面和可选细节的清单。
  */
  async photo(asset: MediaAsset, directory: string, detail = true): Promise<PreparedMedia> {
    const { input, source } = await this.photoSource(asset);
    const rotated = sharp(input, { limitInputPixels: 140_000_000 }).rotate().flatten({ background: '#ffffff' });
    const overall = await rotated
      .clone()
      .resize(2400, 2400, { fit: 'inside', withoutEnlargement: true })
      .toColourspace('srgb')
      .jpeg({ quality: 91 })
      .toBuffer({ resolveWithObject: true });
    const images: string[] = [];
    const frames: InputFrame[] = [];
    const output = await this.writeFrame(directory, 'image', overall, source);
    images.push(output.path);
    frames.push(output.frame);

    // 中心细节只有在模型确实能看到额外像素时才上传，提示词明确人物或动物可能在裁切以外。
    if (detail && source !== 'preview') {
      const metadata = await rotated.metadata();
      const width = Number(metadata.autoOrient?.width ?? metadata.width);
      const height = Number(metadata.autoOrient?.height ?? metadata.height);
      if (Math.min(width, height) >= 1200 && Math.max(width, height) >= 3000) {
        const cropWidth = Math.min(1100, width);
        const cropHeight = Math.min(1100, height);
        const crop: Region = {
          left: Math.floor((width - cropWidth) / 2),
          top: Math.floor((height - cropHeight) / 2),
          width: cropWidth,
          height: cropHeight,
        };
        const cropped = await rotated
          .clone()
          .extract(crop)
          .toColourspace('srgb')
          .jpeg({ quality: 94 })
          .toBuffer({ resolveWithObject: true })
          .catch(() => null);
        if (cropped) {
          const detailOutput = await this.writeFrame(directory, 'detail', cropped, source);
          images.push(detailOutput.path);
          frames.push({ ...detailOutput.frame, crop });
        }
      }
    }
    return { images, manifest: { mediaType: 'photo', frames } };
  }

  /**
  @param asset 待解码的图像。
  @returns 第一个实际可解码的来源；全部离线或不可解码时抛出稳定错误。
  */
  private async photoSource(asset: MediaAsset): Promise<{ input: string | Buffer; source: PictureSource }> {
    for await (const candidate of this.photoCandidates(asset)) {
      try {
        // 文件存在不代表可解码，损坏的高分辨率预览应继续尝试原片内嵌图。
        await sharp(candidate.input, { limitInputPixels: 140_000_000 }).resize(16, 16, { fit: 'inside' }).toBuffer();
        return candidate;
      } catch {
        // 私有路径只留在这里，失败的候选不会进入模型上下文。
      }
    }
    throw new AnalysisError('media_unavailable');
  }

  /**
  @param asset 待处理资产，用目录文件名区分 RAW 和普通照片。
  @returns 依次提供更低优先级的画面；只有前一个失败才读取下一来源。
  */
  private async *photoCandidates(asset: MediaAsset): AsyncGenerator<{ input: string | Buffer; source: PictureSource }> {
    const previews = await this.catalog.previews(asset.id);
    const full = previews.find(({ type }) => type === AssetFileType.FullSize);
    const preview = previews.find(({ type }) => type === AssetFileType.Preview);
    if (mimeTypes.isRaw(asset.originalFileName)) {
      if (full) yield { input: full.path, source: 'fullsize' };
      if (await fileStamp(asset.originalPath)) {
        const embedded = await this.media.extract(asset.originalPath).catch(() => null);
        if (embedded) yield { input: embedded.buffer, source: 'embedded-preview' };
      }
    } else yield { input: asset.originalPath, source: 'original' };
    if (preview) yield { input: preview.path, source: 'preview' };
  }

  /**
  @param directory 当前任务临时目录。
  @param name 由当前程序生成的文件名，无路径分隔符。
  @param image JPEG 字节和实际宽高。
  @param source 最早可用视觉来源。
  @returns App Server 可读的本地路径及不含路径的清单项。
  */
  private async writeFrame(
    directory: string,
    name: string,
    image: { data: Buffer; info: { width: number; height: number } },
    source: InputFrame['source'],
  ) {
    const filename = path.join(directory, name + '.jpg');
    await writeFile(filename, image.data, { mode: 0o600 });
    const frame: InputFrame = {
      source,
      width: image.info.width,
      height: image.info.height,
      sha256: createHash('sha256').update(image.data).digest('hex'),
    };
    return { path: filename, frame };
  }

  /**
  @param asset 待分析视频；从原片读取画面。
  @param directory 私有临时目录。
  @param signal 可中止探测和转码的停止信号。
  @returns 视频代表帧和实测毫秒分段。长视频使用等距代表片段避免全速读取整段。
  */
  async video(asset: MediaAsset, directory: string, signal: AbortSignal): Promise<PreparedMedia> {
    const probeOutput = await execute(
      'ffprobe',
      [
        '-v',
        'error',
        '-select_streams',
        'v:0',
        '-show_entries',
        'stream=duration,start_time,codec_name,pix_fmt:format=duration,start_time',
        '-of',
        'json',
        asset.originalPath,
      ],
      { timeout: 15_000, maxBuffer: 100_000, signal },
    ).catch(() => null);
    if (!probeOutput) throw new AnalysisError(signal.aborted ? 'interrupted' : 'media_unavailable');
    const probe = JSON.parse(probeOutput.stdout) as VideoProbe;
    const { durationMs, startOffsetMs } = videoPlaybackTiming(probe);
    if (!Number.isSafeInteger(durationMs) || durationMs <= 0) throw new AnalysisError('media_unavailable');

    const stream = probe.streams?.[0];
    // 只放宽已验证格式的镜头检测；其他格式及取样 JPEG 的命令保持原样。
    const decodeThreads = stream?.codec_name === 'hevc' && stream.pix_fmt === 'yuv420p10le' ? this.hevcSceneThreads : 1;
    const { cuts, ...sceneScan } = await scanVideoScenes(
      asset.originalPath,
      durationMs,
      signal,
      sceneScanTimeoutMs,
      decodeThreads,
    );
    const scanMode = sceneScan.outcome === 'completed' ? 'scene-cuts' : 'intervals';
    const boundaries = videoBoundaries(durationMs, cuts, scanMode);
    const manifest: AnalysisManifest = { mediaType: 'video', frames: [], segments: [], durationMs, scanMode };
    const images: string[] = [];
    const sampled: Array<VideoEvidenceGap & { frames: SavedVideoFrame[] }> = [];
    let frameCount = 0;
    /**
    保存成功解码的帧，避免为了重排而把多张 JPEG 保留在内存中。
    @param picture 携带实际时间的帧。
    @param frames 所属片段的已保存帧。
    */
    const save = async (picture: DecodedVideoFrame, frames: SavedVideoFrame[]) => {
      const output = await this.writeFrame(directory, 'frame-' + frameCount, picture, 'video-frame');
      frames.push({ ...output, frame: { ...output.frame, timestampMs: picture.timestampMs } });
      frameCount++;
    };
    for (let index = 0; index < boundaries.length - 1; index++) {
      const startMs = boundaries[index];
      const endMs = boundaries[index + 1];
      const frames: SavedVideoFrame[] = [];
      // 低帧率片段可能两次命中同一帧。没有段内帧时回到段首尝试，仍为空则显式保留无证据区间。
      let lastFrameMs = -1;
      for (const fraction of endMs - startMs >= 950 ? [0.25, 0.75, 0] : [0.45, 0]) {
        if (fraction === 0 && frames.length > 0) break;
        const seekMs = Math.floor(startMs + (endMs - startMs) * fraction);
        const frame = await this.videoFrame(asset.originalPath, seekMs, startOffsetMs, signal);
        if (!frame || frame.timestampMs < startMs || frame.timestampMs >= endMs || frame.timestampMs <= lastFrameMs)
          continue;
        lastFrameMs = frame.timestampMs;
        await save(frame, frames);
      }
      sampled.push({ segmentIndex: index, startMs, endMs, frames });
    }

    // 等距回退已经均匀覆盖时长。对镜头扫描只补原片段内的大空档，避免改变切点或增加整片帧预算。
    if (scanMode === 'scene-cuts' && frameCount < maxVideoFrames) {
      const anchors = sampled.map(({ startMs, endMs, frames }) => ({
        startMs,
        endMs,
        frameTimes: frames.map(({ frame }) => frame.timestampMs),
      }));
      for (const { segmentIndex, startMs, endMs, seekMs } of videoSupplementalSeeks(
        anchors,
        maxVideoFrames - frameCount,
      )) {
        const frames = sampled[segmentIndex].frames;
        const frame = await this.videoFrame(asset.originalPath, seekMs, startOffsetMs, signal);
        if (
          frame &&
          frame.timestampMs > startMs &&
          frame.timestampMs < endMs &&
          frames.every((saved) => saved.frame.timestampMs !== frame.timestampMs)
        )
          await save(frame, frames);
      }
    }

    // 补帧按空档优先级执行；提交给模型之前恢复时间顺序和清单中的唯一索引。
    for (const { startMs, endMs, frames } of sampled) {
      const frameIndices: number[] = [];
      for (const saved of frames.sort((a, b) => a.frame.timestampMs - b.frame.timestampMs)) {
        frameIndices.push(images.length);
        images.push(saved.path);
        manifest.frames.push(saved.frame);
      }
      manifest.segments!.push({ startMs, endMs, frameIndices });
    }
    if (images.length === 0) throw new AnalysisError('media_unavailable');
    return { images, manifest, sceneScan };
  }

  /**
  @param input 原视频路径。
  @param seekMs 目标位置，毫秒。
  @param startOffsetMs 容器起始时间，用于把源 PTS 转成播放器相对时间。
  @param signal 停止信号。
  @returns JPEG 字节、分辨率和相对实际时间。这个 seek 没有可解码帧时为空。
  */
  private async videoFrame(
    input: string,
    seekMs: number,
    startOffsetMs: number,
    signal: AbortSignal,
  ): Promise<DecodedVideoFrame | null> {
    const decoded = await execute(
      'ffmpeg',
      [
        '-nostdin',
        '-hide_banner',
        '-loglevel',
        'info',
        '-threads',
        '1',
        '-filter_threads',
        '1',
        '-copyts',
        '-ss',
        String(seekMs / 1000),
        '-i',
        input,
        '-map',
        '0:v:0',
        '-an',
        '-sn',
        '-vf',
        'scale=1280:1280:force_original_aspect_ratio=decrease,showinfo',
        '-frames:v',
        '1',
        '-threads',
        '1',
        '-q:v',
        '3',
        '-f',
        'image2pipe',
        '-vcodec',
        'mjpeg',
        '-',
      ],
      { encoding: 'buffer', timeout: 30_000, maxBuffer: 4_000_000, signal },
    ).catch(() => null);
    if (signal.aborted) throw new AnalysisError('interrupted');
    if (!decoded) return null;
    const { stdout, stderr } = decoded;
    const pts = /pts_time:(-?[\d.]+)/.exec(stderr.toString())?.[1];
    if (!pts || stdout.length === 0) return null;
    const metadata = await sharp(stdout).metadata();
    if (!metadata.width || !metadata.height) throw new AnalysisError('media_unavailable');
    return {
      data: stdout,
      info: { width: metadata.width, height: metadata.height },
      timestampMs: Math.round(Number(pts) * 1000) - startOffsetMs,
    };
  }
}

/** FFprobe 的流起点及片长可缺失。起点为源 PTS，片长为秒数。 */
interface VideoProbe {
  format?: { duration?: string; start_time?: string };
  streams?: { duration?: string; start_time?: string; codec_name?: string; pix_fmt?: string }[];
}

/**
将画面范围换算到播放器时间轴。先开始的音轨可能把容器起点提前。
@param probe FFprobe 返回的首个视频流和容器时间信息。
@returns 从容器起点到画面结束的毫秒数，以及换算实际帧 PTS 所需的容器起点。画面片长未知时使用容器片长。
*/
export function videoPlaybackTiming(probe: VideoProbe): { durationMs: number; startOffsetMs: number } {
  const stream = probe.streams?.[0];
  const formatStart = Number(probe.format?.start_time) || 0;
  const videoStart = Number(stream?.start_time);
  const offset = Number.isFinite(videoStart) ? Math.max(0, videoStart - formatStart) : 0;
  const videoDuration = Number(stream?.duration);
  const duration =
    Number.isFinite(videoDuration) && videoDuration > 0 ? offset + videoDuration : Number(probe.format?.duration);
  return { durationMs: Math.round(duration * 1000), startOffsetMs: Math.round(formatStart * 1000) };
}

/**
@param durationMs 视频总毫秒数。
@param cuts 已检测镜头边界。
@param mode 指示切点可用性。
@returns 至多八个片段的有序边界，短片按切点，长片按时间窗。
*/
export function videoBoundaries(durationMs: number, cuts: number[], mode: AnalysisManifest['scanMode']): number[] {
  const starts = [0];
  if (mode === 'scene-cuts') {
    for (const cut of cuts) {
      if (cut - starts.at(-1)! >= 650 && durationMs - cut >= 650) starts.push(cut);
    }
    if (starts.length <= 8) return [...starts, durationMs];
    // 过多镜头按时间合并相邻片段，保留各区间起点。
    return [...starts.filter((_, index) => index % Math.ceil(starts.length / 8) === 0), durationMs];
  }
  const count = Math.min(8, Math.max(1, Math.ceil(durationMs / 12_000)));
  return [...Array.from({ length: count }, (_, index) => Math.round((durationMs * index) / count)), durationMs];
}

/**
以实测时间为锚点，优先填充补帧后仍最长的空档，再等距分派取样位置。
@param segments 按时间排列的片段，帧时间已排序且位于各自片段内，单位毫秒。
@param remaining 这一条视频剩余的取样尝试预算。
@returns 候选帧时间以及应命中的子区间；失败时可跳过，不扩大预算。
*/
export function videoSupplementalSeeks(
  segments: readonly { startMs: number; endMs: number; frameTimes: readonly number[] }[],
  remaining: number,
): Array<VideoEvidenceGap & { seekMs: number }> {
  const gaps: Array<VideoEvidenceGap & { additions: number }> = [];
  const seeks: Array<VideoEvidenceGap & { seekMs: number }> = [];
  const thresholdMs = 12_000;
  for (const [segmentIndex, segment] of segments.entries()) {
    const anchors = [segment.startMs, ...segment.frameTimes, segment.endMs];
    for (let index = 1; index < anchors.length; index++) {
      if (anchors[index] - anchors[index - 1] > thresholdMs)
        gaps.push({ segmentIndex, startMs: anchors[index - 1], endMs: anchors[index], additions: 0 });
    }
  }
  /** @param gap 待估算的空档。 @returns 当前计划下的相邻帧目标间距，单位毫秒。 */
  const spacing = (gap: VideoEvidenceGap & { additions: number }) => (gap.endMs - gap.startMs) / (gap.additions + 1);
  for (let index = 0; index < remaining && gaps.length > 0; index++) {
    const [largest] = gaps.sort((left, right) => spacing(right) - spacing(left) || left.startMs - right.startMs);
    if (spacing(largest) <= thresholdMs) break;
    largest.additions++;
  }
  for (const { segmentIndex, startMs, endMs, additions } of gaps) {
    for (let index = 1; index <= additions; index++) {
      seeks.push({
        segmentIndex,
        startMs,
        endMs,
        seekMs: Math.floor(startMs + ((endMs - startMs) * index) / (additions + 1)),
      });
    }
  }
  return seeks;
}

/**
@param segment 原始片段边界与模型可用帧序号。
@param review 模型对该片段的评分与精彩帧。
@returns 精彩帧在段内、评分有最少可用证据时为 true。
*/
export function matchesVideoEvidence(segment: SegmentInput, review: VideoReview['segments'][number]): boolean {
  const { frameIndices } = segment;
  const { highlightFrameIndices, stability, focus, exposure, composition, editingValue } = review;
  if (frameIndices.length < 2 && stability.score !== null) return false;
  if (
    frameIndices.length === 0 &&
    (review.subjects.length > 0 || [focus, exposure, composition, editingValue].some(({ score }) => score !== null))
  ) {
    return false;
  }
  return (
    new Set(highlightFrameIndices).size === highlightFrameIndices.length &&
    highlightFrameIndices.every((index) => frameIndices.includes(index))
  );
}
