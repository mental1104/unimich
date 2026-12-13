import { getPanoramaDisplayRatio } from '#lib/managers/panorama-layout.svelte.ts';
import type { TimelineAsset } from '#lib/managers/timeline-manager/types.ts';
import { getAssetRatio } from '#lib/utils/asset-utils.ts';
import { isTimelineAsset, isTimelineAssets } from '#lib/utils/timeline-util.ts';
import { TUNABLES } from '#lib/utils/tunables.ts';
import { JustifiedLayout, type LayoutOptions } from '@immich/justified-layout-wasm';
import type { AssetResponseDto } from '@immich/sdk';
import createJustifiedLayout from 'justified-layout';

const useWasm = TUNABLES.LAYOUT.WASM;

export type CommonJustifiedLayout = {
  containerWidth: number;
  containerHeight: number;
  getTop(boxIdx: number): number;
  getLeft(boxIdx: number): number;
  getWidth(boxIdx: number): number;
  getHeight(boxIdx: number): number;
  getPosition(boxIdx: number): { top: number; left: number; width: number; height: number };
};

export type CommonLayoutOptions = {
  square?: boolean;
  rowHeight: number;
  rowWidth: number;
  spacing: number;
  heightTolerance: number;
};

// 固定列宽，不拉伸最后一行。虚拟滚动和缩略图共用相同坐标，原图比例保持不变。
function squareLayout(count: number, { rowWidth, rowHeight, spacing }: CommonLayoutOptions): CommonJustifiedLayout {
  const width = Math.max(1, rowWidth);
  const target = Math.min(rowHeight, 180);
  const columns = Math.max(1, Math.ceil((width + spacing) / (target + spacing)));
  const size = Math.floor((width + spacing) / columns) - spacing;
  const pitch = size + spacing;
  const getLeft = (i: number) => (i % columns) * pitch;
  const getTop = (i: number) => Math.floor(i / columns) * pitch;
  return {
    containerWidth: count ? Math.min(count, columns) * pitch - spacing : 0,
    containerHeight: count ? Math.ceil(count / columns) * pitch - spacing : 0,
    getLeft,
    getTop,
    getWidth: () => size,
    getHeight: () => size,
    getPosition: (i) => ({ left: getLeft(i), top: getTop(i), width: size, height: size }),
  };
}

export function getJustifiedLayoutFromAssets(
  assets: TimelineAsset[] | AssetResponseDto[],
  options: CommonLayoutOptions,
): CommonJustifiedLayout {
  if (options.square) return squareLayout(assets.length, options);
  if (useWasm) {
    return isTimelineAssets(assets) ? wasmLayoutFromTimeline(assets, options) : wasmLayoutFromDto(assets, options);
  }
  return justifiedLayout(assets, options);
}

/** @param assets 保留原始宽高比的时间线资产。@param options 上游行高和间距配置。@returns 全景占正方形位置的WASM布局。 */
function wasmLayoutFromTimeline(assets: TimelineAsset[], options: LayoutOptions) {
  const aspectRatios = new Float32Array(assets.length);
  for (let i = 0; i < assets.length; i++) {
    aspectRatios[i] = getPanoramaDisplayRatio(assets[i], assets[i].ratio);
  }
  return new JustifiedLayout(aspectRatios, options);
}

/** @param assets 相册或搜索返回的完整资产。@param options 上游行高和间距配置。@returns 全景占正方形位置的WASM布局。 */
function wasmLayoutFromDto(assets: AssetResponseDto[], options: LayoutOptions) {
  const aspectRatios = new Float32Array(assets.length);
  for (let i = 0; i < assets.length; i++) {
    aspectRatios[i] = getPanoramaDisplayRatio(assets[i], getAssetRatio(assets[i]) ?? 1);
  }
  return new JustifiedLayout(aspectRatios, options);
}

type Geometry = ReturnType<typeof createJustifiedLayout>;
class Adapter {
  result;
  width;
  constructor(result: Geometry) {
    this.result = result;
    this.width = 0;
    for (const box of this.result.boxes) {
      if (box.top === 0) {
        this.width = box.left + box.width;
      } else {
        break;
      }
    }
  }

  get containerWidth() {
    return this.width;
  }

  get containerHeight() {
    return this.result.containerHeight;
  }

  getTop(boxIdx: number) {
    return this.result.boxes[boxIdx]?.top;
  }

  getLeft(boxIdx: number) {
    return this.result.boxes[boxIdx]?.left;
  }

  getWidth(boxIdx: number) {
    return this.result.boxes[boxIdx]?.width;
  }

  getHeight(boxIdx: number) {
    return this.result.boxes[boxIdx]?.height;
  }

  getPosition(boxIdx: number) {
    const box = this.result.boxes[boxIdx];
    return { top: box.top, left: box.left, width: box.width, height: box.height };
  }
}

/** @param assets 不修改原始元数据的图库资产。@param options 行高、宽度及间距配置。@returns 与WASM使用同一全景显示比例的JS备用布局。 */
export function justifiedLayout(assets: (TimelineAsset | AssetResponseDto)[], options: CommonLayoutOptions) {
  const adapter = {
    targetRowHeight: options.rowHeight,
    containerWidth: options.rowWidth,
    boxSpacing: options.spacing,
    targetRowHeightTolerange: options.heightTolerance,
    containerPadding: 0,
  };

  const result = createJustifiedLayout(
    assets.map((asset) =>
      getPanoramaDisplayRatio(asset, isTimelineAsset(asset) ? asset.ratio : (getAssetRatio(asset) ?? 1)),
    ),
    adapter,
  );
  return new Adapter(result);
}

export type CommonPosition = {
  top: number;
  left: number;
  width: number;
  height: number;
};
