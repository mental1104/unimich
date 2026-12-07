/** 透视相机状态；角度 yaw/pitch 使用弧度，水平 fov 使用度。 */
export interface SoftwarePanoramaView {
  yaw: number;
  pitch: number;
  fov: number;
}

/** 无 WebGL 时用有界 Canvas 2D 查找表呈现球面内部的透视视口，不显示外部球体。 */
export class SoftwarePanoramaRenderer {
  private readonly source = document.createElement('canvas');
  private readonly sourceContext: CanvasRenderingContext2D;
  private readonly targetContext: CanvasRenderingContext2D;
  private output?: ImageData;
  private lookup?: Uint32Array;
  private previous?: SoftwarePanoramaView;
  private previousTime = NaN;

  /** @param canvas 当前查看器独占的可见画布。@param video 已授权的等距柱状媒体，不转移其释放责任。 */
  constructor(
    private readonly canvas: HTMLCanvasElement,
    private readonly video: HTMLVideoElement,
  ) {
    this.source.width = 1024;
    this.source.height = 512;
    const sourceContext = this.source.getContext('2d', { willReadFrequently: true });
    const targetContext = canvas.getContext('2d');
    if (!sourceContext || !targetContext) throw new Error('Canvas 2D is unavailable');
    this.sourceContext = sourceContext;
    this.targetContext = targetContext;
  }

  /**
  使用缓存的相机采样位置绘制当前帧；尺寸和视角不变时不重复计算投影。
  @param view 有限的相机角度及 15–90 度水平视场角。
  @returns 首帧尚未解码时返回 false；跨域像素不可读或画布错误时抛错。
  */
  draw(view: Readonly<SoftwarePanoramaView>): boolean {
    if (this.video.readyState < this.video.HAVE_CURRENT_DATA || !this.video.videoWidth) return false;
    const scale = Math.min(1, 640 / Math.max(1, this.canvas.clientWidth), 480 / Math.max(1, this.canvas.clientHeight));
    const width = Math.max(1, Math.round(this.canvas.clientWidth * scale));
    const height = Math.max(1, Math.round(this.canvas.clientHeight * scale));
    if (this.canvas.width !== width || this.canvas.height !== height || !this.output) {
      this.canvas.width = width;
      this.canvas.height = height;
      this.output = this.targetContext.createImageData(width, height);
      this.lookup = new Uint32Array(width * height);
      this.previous = undefined;
    }
    const changed =
      !this.previous ||
      this.previous.yaw !== view.yaw ||
      this.previous.pitch !== view.pitch ||
      this.previous.fov !== view.fov;
    if (!changed && this.previousTime === this.video.currentTime) return true;
    if (changed) this.updateLookup(view);
    this.sourceContext.drawImage(this.video, 0, 0, 1024, 512);
    const image = this.sourceContext.getImageData(0, 0, 1024, 512);
    // 两个视图使用同一运行环境的字节序，复制完整 RGBA 像素，不做平台相关的通道拆装。
    const source = new Uint32Array(image.data.buffer, image.data.byteOffset, image.data.byteLength / 4);
    const output = new Uint32Array(
      this.output.data.buffer,
      this.output.data.byteOffset,
      this.output.data.byteLength / 4,
    );
    const lookup = this.lookup!;
    for (let index = 0; index < output.length; index++) output[index] = source[lookup[index]];
    this.targetContext.putImageData(this.output, 0, 0);
    this.previousTime = this.video.currentTime;
    return true;
  }

  /** @param view 当前相机。@returns 只更新内部有界查找表，不读取媒体或创建图形上下文。 */
  private updateLookup(view: Readonly<SoftwarePanoramaView>): void {
    const { width, height } = this.canvas;
    const tangent = Math.tan((view.fov * Math.PI) / 360);
    const yawSin = Math.sin(view.yaw),
      yawCos = Math.cos(view.yaw);
    const pitchSin = Math.sin(view.pitch),
      pitchCos = Math.cos(view.pitch);
    const lookup = this.lookup!;
    for (let row = 0; row < height; row++) {
      const y = ((1 - (2 * (row + 0.5)) / height) * tangent * height) / width;
      for (let column = 0; column < width; column++) {
        const x = ((2 * (column + 0.5)) / width - 1) * tangent;
        const length = Math.hypot(x, y, 1);
        const pitchedY = (y * pitchCos + pitchSin) / length;
        const pitchedZ = (pitchCos - y * pitchSin) / length;
        const worldX = (x / length) * yawCos + pitchedZ * yawSin;
        const worldZ = pitchedZ * yawCos - (x / length) * yawSin;
        const u = Math.atan2(worldX, worldZ) / (2 * Math.PI) + 0.5;
        const v = 0.5 - Math.asin(Math.max(-1, Math.min(1, pitchedY))) / Math.PI;
        const sourceX = Math.floor(u * 1024) % 1024;
        const sourceY = Math.max(0, Math.min(511, Math.floor(v * 512)));
        lookup[row * width + column] = sourceY * 1024 + sourceX;
      }
    }
    this.previous = { ...view };
  }

  /** @returns 释放内部像素和查找表，视频生命周期仍由调用者管理。 */
  dispose(): void {
    this.output = undefined;
    this.lookup = undefined;
    this.source.width = this.source.height = 1;
  }
}
