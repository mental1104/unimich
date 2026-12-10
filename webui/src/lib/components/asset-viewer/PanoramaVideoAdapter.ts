import {
  createPanoramaVideoSource,
  type PanoramaVideoSource,
} from '#lib/components/asset-viewer/panorama-video-source.ts';
import { utils, type Viewer } from '@photo-sphere-viewer/core';
import {
  EquirectangularVideoAdapter,
  type EquirectangularVideoAdapterConfig,
} from '@photo-sphere-viewer/equirectangular-video-adapter';

/** 视频查看器的原片回退选项，不更改官方适配器的其他配置。 */
interface Config extends EquirectangularVideoAdapterConfig {
  fallbackSource: string;
  onProgress?: (seconds: number, playing: boolean) => void;
}

/** 拒绝只有音频的黑屏纹理，转码视频不可解码时只尝试一次原片。 */
export class PanoramaVideoAdapter extends EquirectangularVideoAdapter {
  private readonly fallbackSource: string;
  private readonly onProgress?: (seconds: number, playing: boolean) => void;
  private readonly streams = new Map<HTMLVideoElement, () => void>();
  private currentVideo?: HTMLVideoElement;

  /**
  创建仅在初次加载失败时启用原片回退的适配器。
  @param viewer 由查看器持有的上游实例，生命周期由父组件管理。
  @param config 原片 URL 与上游视频配置；原片失败后直接报告加载失败。
  */
  constructor(viewer: Viewer, config: Config) {
    const { fallbackSource, onProgress, ...videoConfig } = config;
    super(viewer, videoConfig);
    this.fallbackSource = fallbackSource;
    this.onProgress = onProgress;
  }

  /**
  优先加载当前视频，失败时尝试原片并保留本次加载的对象身份。
  @param args 上游全景描述及加载参数，保留投影数据与加载语义。
  @returns 可解码的视频纹理；预览与原片均失败时拒绝，不循环重试。
  */
  override async loadTexture(
    ...args: Parameters<EquirectangularVideoAdapter['loadTexture']>
  ): ReturnType<EquirectangularVideoAdapter['loadTexture']> {
    try {
      return await this.loadPlayableTexture(...args);
    } catch (error) {
      if (args[0].source === this.fallbackSource) {
        throw error;
      }
      const fallback = await this.loadPlayableTexture({ ...args[0], source: this.fallbackSource }, args[1], args[2]);
      // 上游通过对象身份判断加载是否过期；回退仍属于同一次视口请求。
      return { ...fallback, panorama: args[0] };
    }
  }

  /**
  检查实际视频尺寸，拒绝被浏览器降级成纯音频的媒体。
  @param args 上游加载参数；不修改传入全景描述。
  @returns 含有效视频尺寸的纹理；只有音频时释放纹理及媒体资源并拒绝。
  */
  private async loadPlayableTexture(
    ...args: Parameters<EquirectangularVideoAdapter['loadTexture']>
  ): ReturnType<EquirectangularVideoAdapter['loadTexture']> {
    let source = args[0];
    let streamingVideo: HTMLVideoElement | undefined;
    let media: PanoramaVideoSource | undefined;
    if (typeof source.source === 'string') {
      media = createPanoramaVideoSource(source.source, undefined, this.onProgress);
      const video = media.video;
      video.loop = !/\.m3u8(?:[?#]|$)/i.test(source.source);
      streamingVideo = video;
      this.streams.set(video, media.dispose);
      source = { ...source, source: video };
    }
    let data: Awaited<ReturnType<EquirectangularVideoAdapter['loadTexture']>>;
    try {
      data = await super.loadTexture(source, args[1], args[2]);
      await media?.waitForDimensions();
    } catch (error) {
      if (streamingVideo) this.releaseStream(streamingVideo);
      throw error;
    }
    const video: HTMLVideoElement = data.texture.image;
    // loadedmetadata 也可能仅代表音轨可播放，不能据此认定浏览器能解码视频。
    if (video.videoWidth === 0 || video.videoHeight === 0) {
      this.disposeTexture(data);
      video.pause();
      video.removeAttribute('src');
      video.load();
      throw new Error('Video stream cannot be decoded');
    }
    const panoData = data.panoData;
    if (!panoData || panoData.croppedWidth === 0 || panoData.croppedHeight === 0) {
      // 上游投影元数据可能缺失或早于实际视频尺寸，使用已解码尺寸补全；不虚构来源元数据。
      data.panoData = utils.mergePanoData(video.videoWidth, video.videoHeight, {
        ...panoData,
        fullWidth: panoData?.fullWidth || video.videoWidth,
        fullHeight: panoData?.fullHeight || video.videoHeight,
        croppedWidth: video.videoWidth,
        croppedHeight: video.videoHeight,
        croppedX: panoData?.croppedX ?? 0,
        croppedY: panoData?.croppedY ?? 0,
      });
    }
    this.keepVideoTextureUpdating(data.texture);
    // PSV 以描述对象身份丢弃过期加载；使用外部 video 元素也仍属于同一次请求。
    return { ...data, panorama: args[0] };
  }

  /**
  保留切换时的时钟、暂停和音量；异步准备之后的播放被 iPhone 拒绝时允许静音起播。
  @param texture 已加载的实际视频纹理，所有权仍由查看器持有。
  @returns 切换当前媒体并接住自动播放拒绝；两次均被拒绝时保留手动播放按钮。
  */
  protected override switchVideo(texture: Parameters<EquirectangularVideoAdapter['setTexture']>[1]['texture']): void {
    const video: HTMLVideoElement = texture.image;
    const previous = this.currentVideo;
    const paused = previous?.paused ?? !this.config.autoplay;
    const time = previous?.duration === video.duration ? previous.currentTime : 0;
    video.muted = previous?.muted ?? this.config.muted ?? false;
    video.volume = previous?.volume ?? 1;
    previous?.pause();
    previous?.remove();
    this.currentVideo = video;
    if (time > 0) video.currentTime = time;
    if (paused) video.pause();
    else
      void video.play().catch(() => {
        if (this.currentVideo !== video) return;
        video.muted = true;
        return video.play().catch(() => {
          /* 系统仍拒绝时，由原有播放按钮接收下一次用户手势。 */
        });
      });
  }

  /**
  保留 Three 的原生帧回调；回调停滞时按播放时间补传纹理，避免时间前进却始终显示空画面。
  @param texture 本适配器拥有的视频纹理，随查看器销毁；不新增定时器或跨查看器状态。
  @returns 为渲染器的现有 update 路径安装有界兜底，正常帧回调不增加逐帧上传。
  */
  private keepVideoTextureUpdating(
    texture: Awaited<ReturnType<EquirectangularVideoAdapter['loadTexture']>>['texture'],
  ): void {
    const video: HTMLVideoElement = texture.image;
    const update = texture.update.bind(texture);
    let observedVersion = texture.version;
    let lastNativeFrameAt = performance.now();
    let lastFallbackAt = -Infinity;
    let lastFallbackTime = NaN;
    /** @returns 当前帧可用时上传首帧；原生回调静默 150 ms 后，最多以 30 fps 补传新画面。 */
    texture.update = () => {
      update();
      const now = performance.now();
      if (texture.version !== observedVersion) lastNativeFrameAt = now;
      if (
        video.readyState >= video.HAVE_CURRENT_DATA &&
        (texture.version === 0 ||
          (now - lastNativeFrameAt >= 150 &&
            now - lastFallbackAt >= 1000 / 30 &&
            video.currentTime !== lastFallbackTime))
      ) {
        texture.needsUpdate = true;
        lastFallbackTime = video.currentTime;
        lastFallbackAt = now;
      }
      // 自己补传产生的版本号不冒充原生回调恢复，否则只能间歇刷新。
      observedVersion = texture.version;
    };
  }

  /** @param video 本适配器拥有的 HLS 元素。@returns 关闭网络与 MediaSource，不影响其他查看器。 */
  private releaseStream(video: HTMLVideoElement): void {
    if (!this.streams.has(video)) return;
    this.streams.get(video)!();
    this.streams.delete(video);
  }

  /** @param data 已不再使用的视频纹理。@returns 同步释放该纹理的 HLS 请求与 GPU 纹理。 */
  override disposeTexture(data: Parameters<EquirectangularVideoAdapter['disposeTexture']>[0]): void {
    this.releaseStream(data.texture.image);
    super.disposeTexture(data);
  }

  /** @returns 查看器销毁时终止全部分片请求，避免后台持续下载。 */
  override destroy(): void {
    this.currentVideo?.pause();
    this.currentVideo?.remove();
    this.currentVideo = undefined;
    for (const video of this.streams.keys()) this.releaseStream(video);
    super.destroy();
  }
}
