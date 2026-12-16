import { getBaseUrl, type AssetEditsCreateDto, type AssetResponseDto } from '@immich/sdk';

export async function saveCropVersion(asset: AssetResponseDto, edits: AssetEditsCreateDto['edits']) {
  const response = await fetch(`${getBaseUrl()}/fork/assets/${encodeURIComponent(asset.id)}/crop-version`, {
    method: 'POST',
    credentials: 'include',
    headers: { 'Content-Type': 'application/json' },
    body: JSON.stringify({ checksum: asset.checksum, edits }),
  });
  const result = await response.json();
  if (response.status !== 200 || !result.id) throw new Error('Crop version unavailable');
}
