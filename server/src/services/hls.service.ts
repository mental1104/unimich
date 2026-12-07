import {
  BadRequestException,
  GoneException,
  Injectable,
  NotFoundException,
  ServiceUnavailableException,
} from '@nestjs/common';
import { createHash } from 'node:crypto';
import { constants } from 'node:fs';
import { join } from 'node:path';
import {
  HLS_PREVIEW_RESOLUTION,
  HLS_SEGMENT_DURATION,
  HLS_SEGMENT_FILENAME_REGEX,
  HLS_VARIANTS,
  HLS_VERSION,
} from 'src/constants.js';
import { StorageCore } from 'src/cores/storage.core.js';
import { OnEvent } from 'src/decorators.js';
import { AuthDto } from 'src/dtos/auth.dto.js';
import { ConfigFFmpegDto } from 'src/dtos/config.dto.js';
import { CacheControl, ImmichWorker, Permission } from 'src/enum.js';
import type { ArgOf } from 'src/repositories/event.repository.js';
import { BaseService } from 'src/services/base.service.js';
import type { VideoPacketInfo, VideoStreamInfo } from 'src/types.js';
import { PendingEvents } from 'src/utils/event.js';
import { ImmichFileResponse } from 'src/utils/file.js';
import { getCodecString, getOutputSize } from 'src/utils/media.js';

type AssetWithStreamInfo = { videoStream: VideoStreamInfo & { timeBase: number }; packets: VideoPacketInfo };
type Segmentation = { fps: number; framesPerSegment: number; segmentCount: number; segmentDuration: number };
type ApiSession = { lastRequestedSegment: number | null; lastVariantIndex: number | null };

@Injectable()
export class HlsService extends BaseService {
  private pendingSegments = new PendingEvents<'HlsSegmentResult'>({ timeoutMs: 15_000 });
  private pendingInits = new PendingEvents<'HlsInitResult'>({ timeoutMs: 15_000 });
  private pendingSessions = new PendingEvents<'HlsSessionResult'>({ timeoutMs: 5000 });
  private sessions = new Map<string, ApiSession>();

  @OnEvent({ name: 'HlsSessionResult', server: true, workers: [ImmichWorker.Api] })
  onSessionResult(event: ArgOf<'HlsSessionResult'>) {
    this.pendingSessions.complete(event.sessionId, event);
    if (!event.error) {
      return;
    }

    this.sessions.delete(event.sessionId);
    this.pendingSegments.rejectByPrefix(`${event.sessionId}:`, event.error);
    this.pendingInits.rejectByPrefix(`${event.sessionId}:`, event.error);
  }

  @OnEvent({ name: 'HlsSessionEnd', server: true, workers: [ImmichWorker.Api] })
  onSessionEnd({ sessionId }: ArgOf<'HlsSessionEnd'>) {
    this.sessions.delete(sessionId);
    this.pendingSegments.rejectByPrefix(`${sessionId}:`, 'Session ended');
    this.pendingInits.rejectByPrefix(`${sessionId}:`, 'Session ended');
  }

  @OnEvent({ name: 'HlsSegmentResult', server: true, workers: [ImmichWorker.Api] })
  onSegmentResult(event: ArgOf<'HlsSegmentResult'>) {
    this.pendingSegments.complete(this.getSegmentKey(event), event);
  }

  @OnEvent({ name: 'HlsInitResult', server: true, workers: [ImmichWorker.Api] })
  onInitResult(event: ArgOf<'HlsInitResult'>) {
    this.pendingInits.complete(this.getInitKey(event), event);
  }

  /**
   * 为可访问的视频创建 HLS 会话并返回多码率主播放列表。
   * @param auth 视频访问权限上下文。
   * @param assetId 需要播放的视频 UUID。
   * @param variantPathPrefix 子播放列表 URL 前缀；默认空字符串保持原 HLS 接口兼容。
   * @returns 包含分支播放列表相对 URL 的 UTF-8 文本，配置或元数据不可用时抛出 HTTP 异常。
   */
  async getMainPlaylist(
    auth: AuthDto,
    assetId: string,
    variantPathPrefix = '',
    includePreviewVariant = false,
    reusableSessionId?: string,
  ) {
    await this.requireAccess({ auth, permission: Permission.AssetView, ids: [assetId] });
    const { ffmpeg } = await this.getConfig({ withCache: true });
    if (!ffmpeg.realtime.enabled) {
      throw new BadRequestException('Real-time transcoding is not enabled');
    }

    const asset = await this.videoStreamRepository.getForMainPlaylist(assetId);
    if (!asset) {
      throw new NotFoundException('Asset metadata is not yet ready for streaming');
    }

    // Sharing the sessionId allows only one microservices worker to successfully insert to the session table.
    // The microservices worker that creates a session owns the transcoding lifecycle for it.
    const sessionId = reusableSessionId ?? this.cryptoRepository.randomUUID();
    // 复用仅由独立 Fork 入口传入；每次请求仍先核权限、配置和资产元数据。
    if (reusableSessionId) {
      const current = await this.videoStreamRepository.getSession(sessionId);
      if (current && current.expiresAt <= new Date()) {
        throw new GoneException('Playback session expired');
      }
      if (current && current.assetId === assetId && current.expiresAt > new Date()) {
        this.trackSession(sessionId);
        return this.generateMainPlaylist(sessionId, ffmpeg, asset, variantPathPrefix, includePreviewVariant);
      }
    }
    // 必须先监听再广播；本机同步回执或另一 worker 的快速回执也不能丢失。
    const pending = this.pendingSessions.wait(sessionId);
    // 悬停预览与手动播放共用 HLS；显式传递用途，避免预览意外占用核显。
    this.websocketRepository.serverSend('HlsSessionRequest', {
      sessionId,
      assetId,
      ownerId: auth.user.id,
      preview: includePreviewVariant,
    });
    await pending;
    this.trackSession(sessionId);

    return this.generateMainPlaylist(sessionId, ffmpeg, asset, variantPathPrefix, includePreviewVariant);
  }

  /** 返回本客户端是否可用实时 HLS；不创建会话，不读取原片。 */
  async playbackCapabilities() {
    const { ffmpeg } = await this.getConfig({ withCache: true });
    return { version: 1, realtimeTranscoding: ffmpeg.realtime.enabled };
  }

  /**
   * 同一账号、资产、本次打开 ID 生成同一租约；重读主列表不再创建重复转码。
   * @param auth 每次重新校验的当前身份，不支持分享链接。
   * @param assetId 待播放资产 UUID。
   * @param playbackId 客户端每次打开新建的随机 UUID，不是凭据。
   * @returns 含官方分片 URL 的主列表；权限、配置或源元数据不可用时拒绝。
   */
  getReusableMainPlaylist(auth: AuthDto, assetId: string, playbackId: string) {
    return this.getMainPlaylist(
      auth,
      assetId,
      '../../../../assets/' + assetId + '/video/stream/',
      false,
      this.playbackSessionID(auth, assetId, playbackId),
    );
  }

  /** @param auth 当前身份。@param assetId 资产 UUID。@param playbackId 本次打开 ID。@returns 释放该身份派生的会话；不影响其他打开或其他账号。 */
  endReusableSession(auth: AuthDto, assetId: string, playbackId: string) {
    return this.endSession(auth, assetId, this.playbackSessionID(auth, assetId, playbackId));
  }

  /** @param auth 账号身份。@param assetId 资产 UUID。@param playbackId 本次打开 UUID。@returns 账号隔离的确定性 UUID，供数据库主键去重。 */
  private playbackSessionID(auth: AuthDto, assetId: string, playbackId: string) {
    const hash = createHash('sha256')
      .update(JSON.stringify(['fork-playback-v1', auth.user.id, assetId, playbackId]))
      .digest('hex');
    return (
      hash.slice(0, 8) +
      '-' +
      hash.slice(8, 12) +
      '-4' +
      hash.slice(13, 16) +
      '-8' +
      hash.slice(17, 20) +
      '-' +
      hash.slice(20, 32)
    );
  }

  async getMediaPlaylist(auth: AuthDto, assetId: string, sessionId: string, variantIndex: number, position?: number) {
    await this.requireAccess({ auth, permission: Permission.AssetView, ids: [assetId] });

    const asset = await this.videoStreamRepository.getForMediaPlaylist(assetId, sessionId);
    if (!asset) {
      throw new NotFoundException('Asset not found or metadata not yet ready for streaming');
    }

    const segmentation = this.getSegmentation(asset);
    const hintedSegment = position === undefined ? undefined : this.positionToSegmentIndex(segmentation, position);
    this.prewarmVariant(assetId, sessionId, variantIndex, hintedSegment);

    return this.generateMediaPlaylist(asset, segmentation);
  }

  /**
   * 返回 HLS 初始化文件或媒体分片；先注册就绪监听再复查文件，避免错过完成事件。
   * @param auth 已认证的资源访问上下文。
   * @param assetId 原始视频 ID。
   * @param sessionId 当前 HLS 播放会话 ID。
   * @param variantIndex 播放档位索引。
   * @param filename init.mp4 或 seg_N.m4s 文件名。
   * @param initSegment 可选的初始化目标片段索引，供 Seek 使用。
   * @returns 可供 HTTP 控制器发送的文件响应；分片超时或会话失效时拒绝。
   */
  async getSegment(
    auth: AuthDto,
    assetId: string,
    sessionId: string,
    variantIndex: number,
    filename: string,
    initSegment?: number,
  ) {
    const requestStartedAt = Date.now();
    await this.requireAccess({ auth, permission: Permission.AssetView, ids: [assetId] });

    const session = await this.videoStreamRepository.getSession(sessionId);
    if (!session) {
      throw new NotFoundException('Session not found');
    }

    const variantDir = StorageCore.getHlsVariantFolder({ ownerId: auth.user.id, sessionId, variantIndex });
    const path = join(variantDir, filename);
    const response = new ImmichFileResponse({
      path,
      contentType: 'video/mp4',
      cacheControl: CacheControl.PrivateWithCache,
    });

    const isInit = filename === 'init.mp4';
    const apiSession = this.trackSession(sessionId, variantIndex);
    const segmentIndex = this.getSegmentIndex(apiSession, filename, initSegment);
    this.websocketRepository.serverSend('HlsHeartbeat', { sessionId, variantIndex, segmentIndex });

    if (await this.isReadyFile(path, isInit)) {
      if (filename === 'init.mp4' || segmentIndex === 0) {
        this.logger.log(
          `HLS timing stage=api_file session=${sessionId} variant=${variantIndex} file=${filename} cacheHit=true requestMs=${Date.now() - requestStartedAt}`,
        );
      }
      return response;
    }

    const key = isInit
      ? this.getInitKey({ sessionId, variantIndex })
      : this.getSegmentKey({ sessionId, variantIndex, segmentIndex });
    const pending = isInit ? this.pendingInits.wait(key) : this.pendingSegments.wait(key);
    // 首次检查与注册监听之间可能恰好完成文件重命名；监听已注册后复查两种分片。
    if (await this.isReadyFile(path, isInit)) {
      if (isInit) {
        this.pendingInits.complete(key, { sessionId, variantIndex });
      } else {
        this.pendingSegments.complete(key, { sessionId, variantIndex, segmentIndex });
      }
    } else {
      this.websocketRepository.serverSend('HlsSegmentRequest', { sessionId, assetId, variantIndex, segmentIndex });
    }
    await pending;
    if (isInit && !(await this.isReadyFile(path, true))) {
      throw new ServiceUnavailableException('HLS initialization is not ready');
    }
    if (isInit || segmentIndex === 0) {
      this.logger.log(
        `HLS timing stage=api_file session=${sessionId} variant=${variantIndex} file=${filename} cacheHit=false requestMs=${Date.now() - requestStartedAt}`,
      );
    }

    return response;
  }

  /** @param path 会话内媒体路径。@param init 初始化头需要额外排除旧版本留下的空文件。@returns 仅可公开的缓存文件；文件在检查间消失时返回 false。 */
  private async isReadyFile(path: string, init: boolean) {
    if (!(await this.storageRepository.checkFileExists(path, constants.R_OK))) {
      return false;
    }
    if (!init) {
      return true;
    }
    try {
      return (await this.storageRepository.stat(path)).size > 0;
    } catch {
      return false;
    }
  }

  async endSession(auth: AuthDto, assetId: string, sessionId: string): Promise<void> {
    await this.requireAccess({ auth, permission: Permission.AssetView, ids: [assetId] });

    this.websocketRepository.serverSend('HlsSessionEnd', { sessionId });
  }

  /**
   * 根据视频流元数据、转码设置与 URL 前缀组装 HLS 主播放列表。
   * @param sessionId 本次播放会话 UUID。
   * @param ffmpeg 当前允许的 HLS 分辨率、编码器等转码设置。
   * @param asset 视频的流信息及分帧元数据。
   * @param variantPathPrefix 相对于请求 URL 的子播放列表路径前缀。
   * @returns 包含各播放档位的 HLS 主播放列表字符串。
   */
  private generateMainPlaylist(
    sessionId: string,
    ffmpeg: ConfigFFmpegDto,
    asset: AssetWithStreamInfo,
    variantPathPrefix: string,
    includePreviewVariant: boolean,
  ) {
    const fps = (asset.packets.packetCount * asset.videoStream.timeBase) / asset.packets.totalDuration;
    const roundedFps = fps.toFixed(3);
    const sourceResolution = Math.min(asset.videoStream.height, asset.videoStream.width);
    const targetResolution = Math.max(sourceResolution, HLS_VARIANTS[0].resolution);
    const lines = ['#EXTM3U', `#EXT-X-VERSION:${HLS_VERSION}`, '#EXT-X-INDEPENDENT-SEGMENTS'];
    const { videoCodecs, resolutions } = ffmpeg.realtime;
    const variants = HLS_VARIANTS.map((variant, index) => ({ ...variant, index })).sort(
      (a, b) => a.bitrate - b.bitrate,
    );
    for (const { index: i, resolution, bitrate, codec } of variants) {
      const isPreviewVariant = includePreviewVariant && resolution === HLS_PREVIEW_RESOLUTION;
      if (
        resolution > targetResolution ||
        !videoCodecs.includes(codec) ||
        (!isPreviewVariant && !resolutions.includes(resolution))
      ) {
        continue;
      }
      // 与 BaseConfig.shouldScale 保持一致：偶数小源直接保留原尺寸，奇数源仍按档位缩放为偶数。
      // 档位保留最低分辨率回退，但 RESOLUTION 和 codec level 必须描述实际分片，不能虚报放大。
      const keepsSourceSize =
        sourceResolution <= resolution && asset.videoStream.width % 2 === 0 && asset.videoStream.height % 2 === 0;
      const { width, height } = getOutputSize(asset.videoStream, keepsSourceSize ? sourceResolution : resolution);
      // 静音预览的转码不包含音轨；手动播放保留原有音视频声明。
      const codecString = getCodecString(codec, width, height, fps);
      const codecs = includePreviewVariant ? codecString : `${codecString},mp4a.40.2`;
      lines.push(
        `#EXT-X-STREAM-INF:BANDWIDTH=${Math.round(bitrate * 1.35)},RESOLUTION=${width}x${height},CODECS="${codecs}",VIDEO-RANGE=SDR,FRAME-RATE=${roundedFps}`,
        `${variantPathPrefix}${sessionId}/${i}/playlist.m3u8`,
      );
    }
    lines.push('');

    if (lines.length === 4) {
      throw new NotFoundException('No supported variants for this video');
    }

    return lines.join('\n');
  }

  private getSegmentation({ videoStream, packets }: AssetWithStreamInfo): Segmentation {
    const fps = (packets.packetCount * videoStream.timeBase) / packets.totalDuration;
    const framesPerSegment = Math.ceil(HLS_SEGMENT_DURATION * fps);
    const segmentCount = Math.ceil(packets.outputFrames / framesPerSegment);
    return { fps, framesPerSegment, segmentCount, segmentDuration: framesPerSegment / fps };
  }

  private positionToSegmentIndex({ segmentDuration, segmentCount }: Segmentation, position: number) {
    return Math.min(Math.max(Math.floor(position / segmentDuration), 0), segmentCount - 1);
  }

  private generateMediaPlaylist({ packets }: AssetWithStreamInfo, segmentation: Segmentation) {
    const { fps, framesPerSegment, segmentCount, segmentDuration: fullSegmentDuration } = segmentation;
    const lastSegmentFrames = packets.outputFrames - framesPerSegment * (segmentCount - 1);
    const lastSegmentDuration = lastSegmentFrames / fps;

    const lines = [
      '#EXTM3U',
      `#EXT-X-VERSION:${HLS_VERSION}`,
      '#EXT-X-INDEPENDENT-SEGMENTS',
      `#EXT-X-TARGETDURATION:${HLS_SEGMENT_DURATION}`,
      '#EXT-X-MEDIA-SEQUENCE:0',
      '#EXT-X-PLAYLIST-TYPE:VOD',
      '#EXT-X-MAP:URI="init.mp4"',
    ];

    for (let i = 0; i < segmentCount - 1; i++) {
      lines.push(`#EXTINF:${fullSegmentDuration.toFixed(6)},`, `seg_${i}.m4s`);
    }
    lines.push(`#EXTINF:${lastSegmentDuration.toFixed(6)},`, `seg_${segmentCount - 1}.m4s`, '#EXT-X-ENDLIST', '');

    return lines.join('\n');
  }

  private prewarmVariant(assetId: string, sessionId: string, variantIndex: number, hintedSegment?: number) {
    const session = this.sessions.get(sessionId);
    // Initial playback can prewarm before the client asks for its first file.
    // On a quality switch, wait for the client's init/segment request: its
    // actual seek position can differ from the playlist hint and restarting a
    // speculative transcode would discard work before the first segment.
    if (session && session.lastVariantIndex !== null) {
      return;
    }

    const nextSegment = session && session.lastRequestedSegment !== null ? session.lastRequestedSegment + 1 : undefined;
    const segmentIndex = hintedSegment ?? nextSegment ?? 0;
    if (segmentIndex !== undefined) {
      this.websocketRepository.serverSend('HlsSegmentRequest', { sessionId, assetId, variantIndex, segmentIndex });
    }
  }

  private getSegmentKey({ sessionId, variantIndex, segmentIndex }: ArgOf<'HlsSegmentResult'>) {
    return `${sessionId}:${variantIndex}:${segmentIndex}`;
  }

  private getInitKey({ sessionId, variantIndex }: ArgOf<'HlsInitResult'>) {
    return `${sessionId}:${variantIndex}:init`;
  }

  private getSegmentIndex(session: ApiSession, filename: string, initSegment?: number) {
    if (filename.endsWith('.mp4')) {
      // We need to know where to start transcoding, but the init.mp4 has no segment number in its name.
      // We can infer this from the last requested segment, but this can be inaccurate given the client
      // can load cached segments without reaching out to the server. `initSegment` acts as a hint to
      // remove ambiguity when possible.
      return initSegment ?? (session.lastRequestedSegment ?? -1) + 1;
    }
    const segmentIndex = Number.parseInt(HLS_SEGMENT_FILENAME_REGEX.exec(filename)![1]);
    session.lastRequestedSegment = segmentIndex;
    return segmentIndex;
  }

  private trackSession(id: string, variantIndex: number | null = null) {
    const session = this.sessions.get(id);
    if (!session) {
      const newSession = { lastRequestedSegment: null, lastVariantIndex: variantIndex };
      this.sessions.set(id, newSession);
      return newSession;
    }

    if (session.lastVariantIndex !== null && session.lastVariantIndex !== variantIndex) {
      this.pendingSegments.rejectByPrefix(`${id}:${session.lastVariantIndex}:`, 'Variant changed');
      this.pendingInits.rejectByPrefix(`${id}:${session.lastVariantIndex}:`, 'Variant changed');
    }
    session.lastVariantIndex = variantIndex;
    return session;
  }
}
