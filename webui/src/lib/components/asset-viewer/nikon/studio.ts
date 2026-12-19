import { authManager } from '#lib/managers/auth-manager.svelte.ts';
import { photoEditRequest, photoEditUrl, type PhotoEditVersion } from '#lib/services/photo-edit-advice.service.ts';
import { getAssetMediaUrl } from '#lib/utils.ts';
import {
  AssetMediaSize,
  getAssetInfo,
  getAssetMetadata,
  updateAssetMetadata,
  type AssetResponseDto,
} from '@immich/sdk';
import { sha256 } from '@noble/hashes/sha2.js';
import { bytesToHex } from '@noble/hashes/utils.js';
import { canDevelop } from './access.ts';
import { isRecipe, type Recipe } from './recipe.ts';
import { createRenderer, type Adjustments } from './render.ts';
import { validTone } from './tone.ts';

const key = 'fork.nikon-color-v1';
const maxBytes = 128 * 1024 * 1024;
export const defaults: Adjustments = { strength: 1, exposure: 0, temperature: 0 };
export type Settings = { development?: 2; recipe: Recipe; adjustments: Adjustments };

function checkOwner(asset: AssetResponseDto) {
  if (
    !authManager.authenticated ||
    authManager.isSharedLink ||
    asset.ownerId !== authManager.user.id ||
    !canDevelop(asset)
  ) {
    throw new Error('NEF unavailable');
  }
}

// 外部图库的 checksum 可能来自路径，参数另绑定原始内容摘要。
export function restore(value: unknown, digest: string): Settings | undefined {
  if (!value || typeof value !== 'object') return;
  const saved = value as Partial<Settings> & { digest?: string; version?: number };
  if (saved.development !== undefined && saved.development !== 2) return;
  if (saved.version !== 1 || saved.digest !== digest || !isRecipe(saved.recipe) || !saved.adjustments) return;
  const { strength, exposure, temperature, tone } = saved.adjustments;
  if (tone !== undefined && !validTone(tone)) return;
  if (
    [strength, exposure, temperature].some((n) => !Number.isFinite(n)) ||
    strength < 0 ||
    strength > 1 ||
    Math.abs(exposure) > 3 ||
    Math.abs(temperature) > 100
  )
    return;
  return {
    ...(saved.development && { development: saved.development }),
    recipe: saved.recipe,
    adjustments: { strength, exposure, temperature, ...(tone && { tone }) },
  };
}

export async function loadSettings(asset: AssetResponseDto, signal: AbortSignal) {
  checkOwner(asset);
  const rows = await getAssetMetadata({ id: asset.id }, { signal, cache: 'no-store' });
  return rows.find((row) => row.key === key)?.value;
}

export async function original(asset: AssetResponseDto, signal: AbortSignal) {
  checkOwner(asset);
  const url = getAssetMediaUrl({
    id: asset.id,
    size: AssetMediaSize.Original,
    edited: false,
    cacheKey: asset.thumbhash,
  });
  const response = await fetch(url, { signal, cache: 'no-store' });
  if (response.status !== 200 || !response.body || Number(response.headers.get('content-length')) > maxBytes) {
    await response.body?.cancel();
    throw new Error('NEF unavailable');
  }
  let size = 0;
  const limited = response.body.pipeThrough(
    new TransformStream<Uint8Array, Uint8Array>({
      transform(chunk, controller) {
        size += chunk.length;
        if (size > maxBytes) throw new Error('NEF too large');
        controller.enqueue(chunk);
      },
    }),
  );
  const bytes = await new Response(limited).arrayBuffer();
  signal.throwIfAborted();
  return { bytes, digest: bytesToHex(sha256(new Uint8Array(bytes))) };
}

// 堆叠成员使用带时区的数据库时间，详情接口返回 UTC 毫秒。无效时间不能通过校验。
export function sameSource(source: AssetResponseDto, fresh: AssetResponseDto) {
  return (
    source.id === fresh.id &&
    source.checksum === fresh.checksum &&
    Date.parse(source.fileModifiedAt) === Date.parse(fresh.fileModifiedAt)
  );
}

export class SourceCheckError extends Error {}

export async function checkSource(source: AssetResponseDto, signal: AbortSignal) {
  try {
    checkOwner(source);
    const fresh = await getAssetInfo({ id: source.id }, { signal, cache: 'no-store' });
    checkOwner(fresh);
    if (!sameSource(source, fresh)) throw new Error('NEF changed');
  } catch (error) {
    signal.throwIfAborted();
    throw new SourceCheckError('NEF source check failed', { cause: error });
  }
}

export async function saveSettings(asset: AssetResponseDto, digest: string, settings: Settings, signal: AbortSignal) {
  await checkSource(asset, signal);
  const value = { version: 1, digest, ...settings };
  await updateAssetMetadata({ id: asset.id, assetMetadataUpsertDto: { items: [{ key, value }] } }, { signal });
}

export function filename(asset: AssetResponseDto) {
  return asset.originalFileName.slice(0, -4).replaceAll(/[/\\]/g, '_') + '-NEF.jpg';
}

export async function jpeg(image: ImageData, { recipe, adjustments }: Settings) {
  const canvas = document.createElement('canvas');
  const renderer = createRenderer(canvas, image);
  try {
    renderer.render(recipe, adjustments);
    return await new Promise<Blob>((resolve, reject) =>
      canvas.toBlob(
        (blob) => (blob?.type === 'image/jpeg' ? resolve(blob) : reject(new Error('JPEG export failed'))),
        'image/jpeg',
        0.98,
      ),
    );
  } finally {
    renderer.dispose();
    canvas.width = canvas.height = 0;
  }
}

export async function upload(asset: AssetResponseDto, file: Blob, settings: Settings, signal: AbortSignal) {
  await checkSource(asset, signal);
  const body = new FormData();
  const {
    recipe,
    adjustments: { strength, exposure, temperature },
  } = settings;
  body.append('file', file, filename(asset));
  body.append('editor', 'other');
  body.append(
    'note',
    [
      'NEF v1',
      recipe.name,
      recipe.format,
      Math.round(strength * 100) + '%',
      exposure + ' EV',
      'WB ' + temperature,
    ].join(' · '),
  );
  const draft = await photoEditRequest<PhotoEditVersion>(photoEditUrl(asset.id) + '/versions', {
    method: 'POST',
    body,
    signal,
  });
  if (!draft.id || draft.kind !== 'upload') throw new Error('Missing draft');
  return draft.id;
}

export async function commit(asset: AssetResponseDto, id: string, signal: AbortSignal) {
  await checkSource(asset, signal);
  const version = await photoEditRequest<PhotoEditVersion>(
    photoEditUrl(asset.id) + '/versions/' + encodeURIComponent(id) + '/commit',
    { method: 'POST', signal },
  );
  if (version.id !== id || !version.committedAt) throw new Error('Uncommitted draft');
}
