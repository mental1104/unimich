import {
  BadRequestException,
  Injectable,
  InternalServerErrorException,
  NotFoundException,
  ServiceUnavailableException,
} from '@nestjs/common';
import path from 'node:path';
import { fileURLToPath } from 'node:url';
import type { AuthDto } from 'src/dtos/auth.dto.js';
import { CacheControl, Permission } from 'src/enum.js';
import { AccessRepository } from 'src/repositories/access.repository.js';
import { AssetRepository } from 'src/repositories/asset.repository.js';
import { LoggingRepository } from 'src/repositories/logging.repository.js';
import { UAParser } from 'ua-parser-js';
import { z } from 'zod';
import { requireAccess } from 'src/utils/access.js';
import { ImmichFileResponse } from 'src/utils/file.js';
import {
  inspectInsta360Preview,
  insta360Output,
  locateInsta360Preview,
  startInsta360Preview,
  touchInsta360Preview,
} from 'src/utils/insta360-preview.js';
import {
  INSTA360_STREAM_FILE,
  INSTA360_STREAM_VERSION,
  inspectInsta360Stream,
  insta360StreamFile,
  insta360StreamStatus,
  readInsta360StreamPlaylist,
  startInsta360Stream,
  touchInsta360Stream,
} from 'src/utils/insta360-stream.js';

/** 只接收播放器状态，不接收媒体 URL、Cookie、文件路径、任意日志或私人素材。 */
const playbackDiagnostic = z.object({
  stage: z.enum(['media-error', 'hls-error', 'dimensions-error', 'viewer-error']),
  engine: z.enum(['native-hls', 'mse', 'file', 'unknown']),
  code: z.number().int().min(0).max(4),
  ready: z.number().int().min(0).max(4),
  network: z.number().int().min(0).max(3),
  width: z.number().int().min(0).max(32768),
  height: z.number().int().min(0).max(32768),
  time: z.number().min(0).max(86400),
  name: z.string().max(64).regex(/^[a-zA-Z0-9_. -]*$/),
  message: z.string().max(160).regex(/^[\x20-\x7e]*$/),
  build: z.literal('safari-recovery-1'),
}).strict();

/** 仅为显式播放提供 INSV 派生预览；全部读取仍遵守官方资产权限，不注册后台全库任务。 */
@Injectable()
export class Insta360PreviewService {
  private readonly diagnosticTimes = new Map<string, number>();
  /** @param accessRepository 官方资产授权组件。@param assetRepository 原片位置查询组件。 */
  constructor(
    private readonly accessRepository: AccessRepository,
    private readonly assetRepository: AssetRepository,
    private readonly logger: LoggingRepository,
  ) {}

  /**
  记录已授权资产的真实浏览器失败状态，按资产/阶段/错误码节流，最多保留 256 个去重键。
  @param auth 当前身份。@param id 资产 UUID。@param input 只允许固定状态字段。@param userAgent 仅解析浏览器和系统版本，不保存原始头。
  @returns 无内容；未授权或非法载荷先拒绝，不触发生成、不写资产或原片。
  */
  async reportPlaybackDiagnostic(auth: AuthDto, id: string, input: unknown, userAgent: string): Promise<void> {
    await requireAccess(this.accessRepository, { auth, permission: Permission.AssetView, ids: [id] });
    const result = playbackDiagnostic.safeParse(input);
    if (!result.success) throw new BadRequestException('Invalid playback diagnostic');
    const value = result.data;
    // URL 和凭据不得借用诊断消息进入日志。
    if (/:\/\/|\/api\/|bearer|cookie|token|password/i.test(value.message))
      throw new BadRequestException('Unsafe playback diagnostic');
    const key = `${id}:${value.stage}:${value.engine}:${value.code}`;
    const now = Date.now();
    if (now - (this.diagnosticTimes.get(key) ?? 0) < 10_000) return;
    if (this.diagnosticTimes.size >= 256) this.diagnosticTimes.delete(this.diagnosticTimes.keys().next().value!);
    this.diagnosticTimes.set(key, now);
    const agent = UAParser(userAgent);
    this.logger.warn('Insta360 playback diagnostic ' + JSON.stringify({
      id, ...value, browser: agent.browser.name, browserVersion: agent.browser.version,
      os: agent.os.name, osVersion: agent.os.version,
    }));
  }

  /** @param auth 当前身份。@param id 资产 UUID。@param version 可选输出版本，默认保留旧 MP4 入口。@returns 已授权身份，不启动生成。 */
  private async locate(auth: AuthDto, id: string, version?: string) {
    await requireAccess(this.accessRepository, { auth, permission: Permission.AssetView, ids: [id] });
    if (process.env.IMMICH_FORK_INSTA360_ENABLED !== 'true')
      throw new ServiceUnavailableException('Panorama preview disabled');
    const asset = await this.assetRepository.getForVideo(id);
    if (!asset) throw new NotFoundException('Video not found');
    if (path.extname(asset.originalPath).toLowerCase() !== '.insv')
      throw new BadRequestException('Expected INSV video');
    const content = await this.assetRepository.getGlobalContentOriginal(id);
    if (content && (content.state !== 'ready' || content.kind !== 'whole-file')) throw new ServiceUnavailableException('Video content unavailable');
    return locateInsta360Preview(id, content?.path ?? asset.originalPath, version);
  }

  /** @param auth 当前身份。@param id 资产 UUID。@returns 状态只读查询，未播放的资产保持 idle。 */
  async status(auth: AuthDto, id: string) {
    return { state: await inspectInsta360Preview(await this.locate(auth, id)) };
  }

  /** @param auth 当前身份。@param id 用户显式播放的资产 UUID。@returns 生成状态；忙碌时以可重试 503 明确拒绝。 */
  async prepare(auth: AuthDto, id: string) {
    const preview = await this.locate(auth, id);
    const worker = fileURLToPath(new URL('../bin/insta360-preview.js', import.meta.url));
    const state = await startInsta360Preview(preview, worker);
    if (state === 'busy') throw new ServiceUnavailableException('Panorama renderer busy; retry shortly');
    return { state };
  }

  /** @param auth 当前身份。@param id 资产 UUID。@returns 完整 MP4 的鉴权 Range 响应；读取文件不会启动拼接。 */
  async playback(auth: AuthDto, id: string) {
    const preview = await this.locate(auth, id);
    if ((await inspectInsta360Preview(preview)) !== 'ready') throw new NotFoundException('Panorama preview not ready');
    await touchInsta360Preview(preview);
    return new ImmichFileResponse({
      path: insta360Output(preview),
      contentType: 'video/mp4',
      cacheControl: CacheControl.PrivateWithCache,
    });
  }

  /** @param auth 当前身份。@param id 资产 UUID。@returns HLS 首段和完成状态，查询不生成。 */
  async streamStatus(auth: AuthDto, id: string) {
    return insta360StreamStatus(await this.locate(auth, id, INSTA360_STREAM_VERSION));
  }

  /** @param auth 当前身份。@param id 用户点击播放的 UUID。@param positionSeconds 实际播放秒数。@returns 仅申请前方有界窗口，不等待整段完成。 */
  async prepareStream(auth: AuthDto, id: string, positionSeconds = 0) {
    if (typeof positionSeconds !== 'number' || !Number.isFinite(positionSeconds) || positionSeconds < 0)
      throw new BadRequestException('Invalid playback position');
    const preview = await this.locate(auth, id, INSTA360_STREAM_VERSION);
    const worker = fileURLToPath(new URL('../bin/insta360-stream.js', import.meta.url));
    const state = await startInsta360Stream(preview, worker, positionSeconds);
    if (state === 'busy') throw new ServiceUnavailableException('Panorama renderer busy; retry shortly');
    if (state === 'failed') throw new InternalServerErrorException('Panorama generation failed');
    return insta360StreamStatus(preview);
  }

  /**
  读取渐进清单或完整 TS 分片，每次均重新验证资产权限；不允许任意路径和原片数据读取。
  @param auth 当前身份。@param id 资产 UUID。@param filename 固定清单或片段名。
  @param sharedParams 可选 key/slug 查询串，清单子请求继续携带共享链接身份。
  @returns 清单文本或受控文件响应；片段读取不会启动拼接。
  */
  async streamFile(
    auth: AuthDto,
    id: string,
    filename: string,
    sharedParams = '',
  ): Promise<string | ImmichFileResponse> {
    const preview = await this.locate(auth, id, INSTA360_STREAM_VERSION);
    if (!INSTA360_STREAM_FILE.test(filename)) throw new NotFoundException('Stream file not found');
    if ((await inspectInsta360Stream(preview)) !== 'ready') throw new NotFoundException('Panorama stream not ready');
    await touchInsta360Stream(preview);
    const file = insta360StreamFile(preview, filename);
    if (filename.endsWith('.m3u8')) {
      const playlist = await readInsta360StreamPlaylist(preview, filename);
      // 相对 URI 不继承主清单查询串，显式把共享链接参数传递给每个受控子请求。
      return playlist.replaceAll(/^(?!#)(\S+)$/gm, (line) =>
        INSTA360_STREAM_FILE.test(line) && sharedParams ? `${line}?${sharedParams}` : line,
      );
    }
    return new ImmichFileResponse({
      path: file,
      contentType: 'video/mp2t',
      cacheControl: CacheControl.PrivateWithCache,
    });
  }
}
