import {
  photoEditRequest,
  photoEditUrl,
  type PhotoEditOverview,
  type PhotoEditProject,
} from '#lib/services/photo-edit-advice.service.ts';
import { getDimensions } from '#lib/utils/asset-utils.ts';
import { geometry, identity, type Geometry, type Operation, type Projection } from '#lib/utils/version-geometry.ts';
import {
  getAssetEdits,
  getAssetInfo,
  getAssetMetadata,
  getStack,
  updateAssetMetadata,
  type AssetResponseDto,
  type StackResponseDto,
} from '@immich/sdk';
import { sha256 } from '@noble/hashes/sha2.js';
import { bytesToHex } from '@noble/hashes/utils.js';
import { queryOptions } from '@tanstack/svelte-query';
import { reviewDetails } from './framing.query.ts';
import { matchPreviews } from './version-match.ts';

const key = 'fork.crop-geometry-v1';
type Asset = AssetResponseDto;
type Base = { root: Asset; output: Geometry; estimated?: boolean };
const hash = (value: string) => bytesToHex(sha256(new TextEncoder().encode(value)));
const fingerprint = (child: string, source: string) => hash(child + ':' + source);
function original(asset: Asset) {
  if (!asset.exifInfo || !asset.hasMetadata || !asset.checksum || asset.isTrashed) return;
  const { width, height } = getDimensions(asset.exifInfo);
  if (width && height) return geometry({ width, height, matrix: identity }, []);
}
function internal(asset: Asset) {
  return asset.id[14] === '8' || asset.originalFileName?.toLowerCase() === 'crop-' + asset.id + '.jpg';
}
// 与 Go photoOriginalOperationID 一致，用户填写的备注本身不能证明实际裁切。
function provesCrop(parent: Asset, child: Asset, recipe: string) {
  const bytes = sha256(
    new TextEncoder().encode(['fork-photo-original-v1', parent.id, parent.checksum, recipe].join('\0')),
  );
  bytes[6] = (bytes[6] & 15) | (child.id[14] === '8' ? 128 : 64);
  bytes[8] = (bytes[8] & 63) | 128;
  return bytesToHex(bytes.subarray(0, 16)) === child.id.replaceAll('-', '');
}
async function baseFor(
  asset: Asset,
  signal: AbortSignal,
  external: boolean,
  depth = 0,
  knownStack?: StackResponseDto,
): Promise<Base | undefined> {
  const frame = original(asset);
  if (!frame || depth > 12) return;
  const own = { root: asset, output: frame };
  if (
    !internal(asset) &&
    (!external || !asset.stack || (asset.exifInfo as Projection['exif'])?.capture?.regions?.length)
  )
    return own;
  const metadata = internal(asset) ? await getAssetMetadata({ id: asset.id }, { signal }) : [];
  const saved = metadata.find((m) => m.key === key)?.value;
  const index = await photoEditRequest<PhotoEditOverview>(photoEditUrl(), { signal });
  async function source(id: string) {
    const parent = await getAssetInfo({ id }, { signal });
    if (parent.id === id && parent.ownerId === asset.ownerId && original(parent)) return parent;
  }
  if (saved) {
    const id = index.projects.find((p) => fingerprint(asset.id, p.assetId) === saved.source)?.assetId;
    if (!id || saved.checksum !== hash(asset.checksum)) return;
    const root = await source(id);
    if (!root || hash(root.checksum) !== saved.sourceChecksum) return;
    const size = original(root)!;
    const m = saved.matrix;
    if (
      saved.width !== frame.width ||
      saved.height !== frame.height ||
      saved.sourceWidth !== size.width ||
      saved.sourceHeight !== size.height ||
      !Array.isArray(m) ||
      m.length !== 6 ||
      m.some((v: unknown) => !Number.isSafeInteger(v)) ||
      Math.abs(m[0] * m[3] - m[1] * m[2]) !== 1 ||
      m.slice(0, 4).reduce((sum: number, v: number) => sum + Math.abs(v), 0) !== 2
    )
      return;
    return { root, output: { ...frame, matrix: saved.matrix } };
  }
  if (!asset.stack) return own;
  const stack =
    knownStack?.id === asset.stack.id && knownStack.assets.length === asset.stack.assetCount
      ? knownStack
      : await getStack({ id: asset.stack.id }, { signal });
  if (stack.assets.every((a) => a.id !== asset.id)) return;
  const ids = new Set(stack.assets.filter((a) => a.ownerId === asset.ownerId && a.id !== asset.id).map((a) => a.id));
  for (const { assetId } of index.projects.filter((p) => ids.has(p.assetId)).slice(0, 16)) {
    const project = await photoEditRequest<PhotoEditProject>(photoEditUrl(assetId), { signal });
    const record = project.versions.find((v) => v.id === asset.id && v.committedAt);
    if (!record || project.assetId !== assetId) continue;
    const parentId = record.parentId ?? assetId;
    if (!ids.has(parentId)) return;
    const parent = await source(parentId);
    if (!parent) return;
    const recipe = record.note?.slice('Unimich crop '.length);
    if (record.note?.startsWith('Unimich crop ') && provesCrop(parent, asset, recipe)) {
      const base = await baseFor(parent, signal, false, depth + 1, stack);
      const output = base && geometry(base.output, JSON.parse(recipe));
      if (base && output && output.width === frame.width && output.height === frame.height) return { ...base, output };
      return;
    }
    if (external && !parent.isEdited && !asset.isEdited && !internal(asset)) {
      const output = await matchPreviews(parent, asset, original(parent)!, frame, signal);
      if (output) return { root: parent, output, estimated: true };
    }
    return;
  }
  return own;
}

// 只保存几何及不可直接还原资产 ID 的指纹。每次读取仍需有原片权限。
export async function saveGeometry(asset: Asset, id: string, edits: Operation[]) {
  const signal = AbortSignal.timeout(8000);
  const [base, child] = await Promise.all([baseFor(asset, signal, false), getAssetInfo({ id }, { signal })]);
  if (!base || child.id !== id || child.ownerId !== asset.ownerId || !child.checksum) return;
  const output = geometry(base.output, edits);
  if (!output) return;
  const { root } = base;
  const { width, height } = original(root)!;
  const value = {
    ...output,
    source: fingerprint(id, root.id),
    parent: fingerprint(id, asset.id),
    sourceChecksum: hash(root.checksum),
    checksum: hash(child.checksum),
    sourceWidth: width,
    sourceHeight: height,
    edits,
  };
  await updateAssetMetadata({ id, assetMetadataUpsertDto: { items: [{ key, value }] } }, { signal });
}
async function load(
  asset: Asset,
  signal: AbortSignal,
  external: boolean,
  manual: boolean,
  knownStack?: StackResponseDto,
): Promise<Projection | null> {
  const base = await baseFor(asset, signal, external, 0, knownStack);
  if (!base || (!asset.isEdited && base.root.id === asset.id)) return null;
  const { root } = base;
  let output = base.output;
  if (asset.isEdited) {
    const response = await getAssetEdits({ id: asset.id }, { signal });
    if (response.assetId !== asset.id || response.edits.length === 0) return null;
    const mapped = geometry(output, response.edits);
    if (!mapped) return null;
    output = mapped;
  }
  const map: Projection = { source: original(root)!, output, exif: root.exifInfo!, estimated: base.estimated };
  if (manual && !root.isEdited && root.id !== asset.id && !map.estimated) {
    const details = await reviewDetails(root.id, signal).catch(() => undefined);
    if (details?.asset.checksum === root.checksum && !details.asset.isEdited) map.manual = details.entry.manual;
  }
  return map;
}
export function versionFocusQuery(
  asset: Asset,
  enabled: boolean,
  external: boolean,
  manual = false,
  knownStack?: StackResponseDto,
) {
  return queryOptions({
    queryKey: [
      key,
      asset.ownerId,
      asset.id,
      asset.checksum,
      asset.originalFileName,
      asset.thumbhash,
      asset.updatedAt,
      asset.isEdited,
      asset.stack?.id,
      asset.stack?.assetCount,
      asset.exifInfo?.exifImageWidth,
      asset.exifInfo?.exifImageHeight,
      asset.exifInfo?.orientation,
      (asset.exifInfo as Projection['exif'])?.capture?.regions,
      external,
      manual,
    ],
    enabled:
      enabled &&
      asset.hasMetadata &&
      !asset.isTrashed &&
      !!original(asset) &&
      (asset.isEdited || internal(asset) || (external && !!asset.stack)),
    retry: false,
    gcTime: 0,
    queryFn: ({ signal }) => load(asset, signal, external, manual, knownStack).catch(() => null),
  });
}
