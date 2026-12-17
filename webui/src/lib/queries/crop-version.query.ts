import { getBaseUrl, type AssetEditsCreateDto, type AssetResponseDto } from '@immich/sdk';
import { saveGeometry } from './version-focus.query.ts';

export async function saveCropVersion(asset: AssetResponseDto, edits: AssetEditsCreateDto['edits']) {
  const response = await fetch(`${getBaseUrl()}/fork/assets/${encodeURIComponent(asset.id)}/crop-version`, {
    method: 'POST',
    credentials: 'include',
    headers: { 'Content-Type': 'application/json' },
    body: JSON.stringify({ checksum: asset.checksum, edits }),
  });
  const result = await response.json();
  if (response.status !== 200 || !result.id) throw new Error('Crop version unavailable');
  const id: string = result.id;
  // 成片已经提交。辅助元数据写入失败时仍可从可验证的裁切记录恢复。
  await saveGeometry(asset, result.id, edits).catch(() => console.warn('Crop geometry snapshot unavailable'));
  return id;
}
