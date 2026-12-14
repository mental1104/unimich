import { comparisonRows, type PhotoExif } from '#lib/utils/photo-review.ts';
import type { MessageFormatter } from 'svelte-i18n';
import { compositionFields, exposureSeconds } from './composition-geometry.ts';

export function comparePair(a: PhotoExif, b: PhotoExif, t: MessageFormatter, locale: string) {
  const rows = comparisonRows(compositionFields(a, t, locale), compositionFields(b, t, locale)).map(
    ({ name, value, old }) => {
      // 两边都记录了同一参数才判断差异。快门的分数和十进制写法可能等价。
      const differs =
        !!value &&
        !!old &&
        (name === t('exposure_time')
          ? exposureSeconds(a.exposureTime) !== exposureSeconds(b.exposureTime)
          : value !== old);
      return { name, a: value, b: old, differs };
    },
  );
  const changes = new Set(rows.filter((row) => row.differs).map((row) => row.name));
  const exercise = () => {
    if (changes.has(t('focal_length'))) return t('framing_pair.focal');
    if (
      changes.has(t('white_balance_temperature')) ||
      changes.has(t('white_balance')) ||
      changes.has(t('white_balance_fine_tune'))
    ) {
      return t('framing_pair.color');
    }
    if (changes.has(t('f_number'))) return t('framing_pair.aperture');
    if (changes.has(t('exposure_time'))) return t('framing_pair.shutter');
    if (changes.has(t('iso'))) return t('framing_pair.iso');
    if (changes.has(t('photo_review.ev'))) return t('framing_pair.ev');
    return t('framing_pair.framing');
  };
  return { rows, exercise: exercise(), changed: changes.size > 0 };
}
