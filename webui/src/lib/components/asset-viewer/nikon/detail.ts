// 为高光预留约 0.8 EV。恢复中暗部亮度后逐步降低斜率，避免蓝天等单通道过早截断。
export const headroom = 0.58;
export const highlightCurve = Uint8Array.from({ length: 256 }, (_, i) => {
  const knee = 112;
  const gain = headroom ** (-1 / 2.4);
  if (i <= knee) return Math.round(i * gain);
  const x = (i - knee) / (255 - knee);
  const start = knee * gain;
  return Math.round(start + ((255 - start) * Math.expm1(-x)) / Math.expm1(-1));
});

// 显影后只保留三行原始采样。平坦区域平滑色噪，有纹理时仅增强亮度，限制边缘光晕。
export function refine({ width, height, data }: ImageData) {
  if (width < 3 || height < 3) return;
  const stride = width * 4;
  let above = data.slice(0, stride);
  let row = data.slice(stride, 2 * stride);
  let below = new Uint8ClampedArray(stride);
  for (let y = 1; y < height - 1; y++) {
    below.set(data.subarray((y + 1) * stride, (y + 2) * stride));
    for (let x = 4; x < stride - 4; x += 4) {
      const dest = y * stride + x;
      const i = x + 1;
      const high = Math.max(row[i - 4], row[i], row[i + 4], above[i], below[i]);
      const low = Math.min(row[i - 4], row[i], row[i + 4], above[i], below[i]);
      const range = high - low;
      if (range <= 5) {
        for (let c = x; c < x + 3; c++) {
          const delta = (row[c - 4] + row[c + 4] + above[c] + below[c] - 4 * row[c]) / 5;
          if (Math.abs(delta) <= 4) data[dest + c - x] = row[c] + delta;
        }
      } else {
        const average =
          (row[i - 4] +
            row[i + 4] +
            above[i] +
            below[i] +
            0.5 * (above[i - 4] + above[i + 4] + below[i - 4] + below[i + 4])) /
          6;
        const offset = Math.max(-7, Math.min(7, (row[i] - average) * Math.min(0.75, (range - 5) / 12)));
        data[dest] = row[x] + offset;
        data[dest + 1] = row[x + 1] + offset;
        data[dest + 2] = row[x + 2] + offset;
      }
    }
    const temp = above;
    above = row;
    row = below;
    below = temp;
  }
}
