/**
从完整等距柱状缩略图生成静态球面投影，不读取文件或改变原图。
@param source 完整2:1的RGBA等距柱状像素；裁切全景不进入此路径。
@param size 输出正方形边长，1至512像素；圆盘以外透明。
@returns 新建的球面RGBA像素；尺寸不支持时抛出错误，由组件回退原缩略图。
*/
export function projectPanoramaSphere(source: ImageData, size = 256): ImageData {
  if (Math.abs(source.width / source.height - 2) > 0.02 || !Number.isSafeInteger(size) || size < 1 || size > 512) {
    throw new Error('Unsupported panorama thumbnail dimensions');
  }
  const output = new ImageData(size, size);
  const radius = size / 2;
  for (let row = 0; row < size; row++) {
    for (let col = 0; col < size; col++) {
      const x = (col + 0.5 - radius) / radius;
      const y = (radius - row - 0.5) / radius;
      const distance = Math.hypot(x, y);
      if (distance >= 1) continue;
      const z = Math.sqrt(1 - distance * distance);
      const u = (0.5 + Math.atan2(x, z) / (2 * Math.PI)) * source.width - 0.5;
      const v = (0.5 - Math.asin(y) / Math.PI) * source.height - 0.5;
      const left = Math.floor(u);
      const top = Math.floor(v);
      const dx = u - left;
      const dy = v - top;
      const target = (row * size + col) * 4;
      // 横向环绕经度接缝，纵向夹紧极点；边缘轻微阴影和一像素羽化呈现球形轮廓。
      for (let channel = 0; channel < 4; channel++) {
        let value = 0;
        for (let iy = 0; iy < 2; iy++) {
          for (let ix = 0; ix < 2; ix++) {
            const sx = (left + ix + source.width) % source.width;
            const sy = Math.max(0, Math.min(source.height - 1, top + iy));
            value += source.data[(sy * source.width + sx) * 4 + channel] * (ix ? dx : 1 - dx) * (iy ? dy : 1 - dy);
          }
        }
        output.data[target + channel] =
          value * (channel === 3 ? Math.min(1, (1 - distance) * radius) : 0.75 + 0.25 * z);
      }
    }
  }
  return output;
}
