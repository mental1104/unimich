import type { ExifResponseDto } from '@immich/sdk';
import type { MessageFormatter, Translations } from 'svelte-i18n';

const whitespace = /\s+/;

const isWordChar = (char: string | undefined) => char !== undefined && /\w/.test(char);

/**
Builds the display name of a camera from its EXIF make and model.

Many cameras (e.g. Canon) already include the manufacturer in the model
(`Canon EOS R6m2`), so prefixing the make again would produce "Canon Canon EOS R6m2".
The make is only prepended when the model does not already start with it.
Makes made up of several words are matched word by word, since the model usually
repeats only part of them: `NIKON CORPORATION` / `NIKON D850` and
`EASTMAN KODAK COMPANY` / `KODAK EASYSHARE C875`.
*/
export const getCameraName = (make?: string | null, model?: string | null): string => {
  const trimmedMake = make?.trim() ?? '';
  const trimmedModel = model?.trim() ?? '';

  if (!trimmedMake) {
    return trimmedModel;
  }

  if (!trimmedModel) {
    return trimmedMake;
  }

  const lowerModel = trimmedModel.toLowerCase();
  const modelIncludesMake = trimmedMake
    .toLowerCase()
    .split(whitespace)
    .some((word) => lowerModel.startsWith(word) && !isWordChar(lowerModel[word.length]));

  return modelIncludesMake ? trimmedModel : `${trimmedMake} ${trimmedModel}`;
};

// Go 详情响应的可选扩展。沿用 SDK 的 EXIF 类型，兼容不附带白平衡的列表、旧服务和共享响应。
type CameraExif = ExifResponseDto & {
  whiteBalance?: { mode?: string; temperature?: number; fineTune?: string };
};

const whiteBalanceModes = new Map<string, Translations>([
  ['auto', 'white_balance_auto'],
  ['auto (ambience priority)', 'white_balance_ambience'],
  ['black & white', 'white_balance_bw'],
  ['cloudy', 'white_balance_cloudy'],
  ['custom', 'white_balance_custom'],
  ['daylight', 'white_balance_daylight'],
  ['daylight fluorescent', 'white_balance_daylight_fluorescent'],
  ['direct sunlight', 'white_balance_sunny'],
  ['flash', 'white_balance_flash'],
  ['fluorescent', 'white_balance_fluorescent'],
  ['incandescent', 'white_balance_incandescent'],
  ['manual', 'white_balance_manual'],
  ['manual temperature (kelvin)', 'white_balance_manual'],
  ['natural auto', 'white_balance_natural_auto'],
  ['natural light auto', 'white_balance_natural_auto'],
  ['pc set', 'white_balance_pc'],
  ['preset', 'preset'],
  ['shade', 'white_balance_shade'],
  ['sunny', 'white_balance_sunny'],
  ['tungsten', 'white_balance_tungsten'],
  ['underwater', 'white_balance_underwater'],
]);

export function getWhiteBalanceSettings(
  exif: CameraExif,
  t: MessageFormatter,
  detail?: CameraExif,
): [string, string][] {
  const whiteBalance = exif.whiteBalance ?? detail?.whiteBalance;
  const settings: [string, string][] = [];
  if (!whiteBalance) return settings;

  const mode = whiteBalance.mode?.trim();
  if (mode) {
    const numbered = /^(auto|custom|pc set)\s*(\d+)$/i.exec(mode);
    const key = whiteBalanceModes.get((numbered?.[1] ?? mode).toLowerCase());
    const label = key ? t(key) + (numbered ? ' ' + numbered[2] : '') : mode;
    settings.push([t('white_balance'), label]);
  }
  const temperature = whiteBalance.temperature;
  if (temperature && Number.isSafeInteger(temperature) && temperature > 0) {
    settings.push([t('white_balance_temperature'), temperature + ' K']);
  }
  const fineTune = whiteBalance.fineTune?.trim();
  if (fineTune) settings.push([t('white_balance_fine_tune'), fineTune]);
  return settings;
}
