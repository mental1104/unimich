import { MediaType, QueryType } from '#lib/constants.ts';
import type { SearchExifCondition } from '#lib/types.ts';
import type { FileNameRule } from '#lib/utils/file-search-rules.ts';
import { mediaCategories } from '#lib/utils/media-categories.ts';
import type { SearchPresetConditions } from '#lib/utils/search-presets.ts';
import { DateTime } from 'luxon';

/** 编辑器可直接添加的原子字段；人物、标签等关系条件沿用搜索栏捕获，编辑时原样保留。 */
export type SearchRuleField =
  | 'fileName'
  | 'directory'
  | 'query'
  | 'mediaType'
  | 'mediaCategory'
  | 'country'
  | 'state'
  | 'city'
  | 'make'
  | 'model'
  | 'lensModel'
  | 'takenAfter'
  | 'takenBefore'
  | 'isFavorite'
  | 'isArchive'
  | 'versionCount'
  | 'rating'
  | 'iso'
  | 'fNumber'
  | 'exposureTime'
  | 'focalLength';

/** @param field 所选原子字段。@param input 文本值；曝光时间单位为秒。@param operator EXIF比较运算符。@param queryType 搜索文字的匹配模式。@returns 可持久化条件；无效输入抛错，绝不改变现有草稿。 */
export function createSearchRule(
  field: SearchRuleField,
  input: string,
  operator: SearchExifCondition['operator'],
  queryType: QueryType,
  fileOptions?: { operator: FileNameRule['operator']; recursive: boolean },
): SearchPresetConditions {
  const value = input.trim();
  if (field === 'isFavorite' || field === 'isArchive') return { [field]: true };
  if (!value) throw new Error('Condition value is required');
  switch (field) {
    case 'fileName': {
      const values = [
        ...new Set(
          value
            .split(/\r?\n/)
            .map((item) => item.trim())
            .filter(Boolean),
        ),
      ];
      if (values.length > 20 || values.some((item) => item.length > 256 || item.includes('\0')))
        throw new Error('Invalid file names');
      return { fileName: { operator: fileOptions?.operator ?? 'startsWith', values } };
    }
    case 'directory': {
      if (
        !value.startsWith('/') ||
        value.length > 4096 ||
        value.includes('\0') ||
        value.split('/').some((part) => part === '.' || part === '..')
      )
        throw new Error('Invalid directory');
      return {
        directory: { path: value === '/' ? '/' : value.replace(/\/+$/, ''), recursive: fileOptions?.recursive ?? true },
      };
    }
    case 'mediaCategory': {
      const category = mediaCategories.find(({ id }) => id === value);
      if (!category) throw new Error('Invalid media category');
      return { mediaCategory: category.id };
    }
    case 'mediaType': {
      if (value !== MediaType.Image && value !== MediaType.Video) throw new Error('Invalid media type');
      return { mediaType: value };
    }
    case 'versionCount': {
      const versionCount = Number(value);
      if (!Number.isSafeInteger(versionCount) || versionCount < 0 || versionCount > 2_147_483_647)
        throw new Error('Invalid version count');
      return { versionCount };
    }
    case 'rating': {
      if (value === 'none') return { rating: null };
      const rating = Number(value);
      if (!Number.isSafeInteger(rating) || rating < 0 || rating > 5) throw new Error('Invalid rating');
      return { rating };
    }
    case 'iso':
    case 'fNumber':
    case 'exposureTime':
    case 'focalLength': {
      const number = Number(value);
      if (!Number.isFinite(number) || number < 0) throw new Error('Invalid EXIF value');
      return { exifConditions: [{ field, operator, value: number }] };
    }
    case 'takenAfter':
    case 'takenBefore': {
      if (
        !/^\d{4}-\d{2}-\d{2}(?:T\d{2}:\d{2}:\d{2}(?:Z|[+-]\d{2}:\d{2}))?$/.test(value) ||
        !DateTime.fromISO(value).isValid
      )
        throw new Error('Invalid date');
      return { [field]: value };
    }
    case 'query': {
      if (value.length > 2000) throw new Error('Query too long');
      return { query: { value, type: queryType } };
    }
    default: {
      if (value.length > 256) throw new Error('Condition too long');
      return { [field]: value };
    }
  }
}
