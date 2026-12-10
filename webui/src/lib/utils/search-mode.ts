import { QueryType, validQueryTypes } from '#lib/constants.ts';
import type { MetadataSearchDto, SmartSearchDto } from '@immich/sdk';

const QUERY_TYPE_KEY = 'searchQueryType';
const MODE_REVISION_KEY = 'searchQueryTypeSemanticRevision';
const MODE_REVISION = '1';

/** @param storage 当前浏览器的本地偏好。@returns 一次迁移旧描述默认值后的模式；后来明确选择的文字模式继续保留。 */
export const getDefaultSearchMode = (storage: Pick<Storage, 'getItem' | 'setItem'>): QueryType => {
  let selected = storage.getItem(QUERY_TYPE_KEY) as QueryType;
  if (storage.getItem(MODE_REVISION_KEY) !== MODE_REVISION) {
    storage.setItem(MODE_REVISION_KEY, MODE_REVISION);
    if (selected === QueryType.DESCRIPTION) {
      selected = QueryType.SMART;
      storage.setItem(QUERY_TYPE_KEY, selected);
    }
  }
  return validQueryTypes.has(selected) ? selected : QueryType.SMART;
};

/**
 * @param input 旧网页地址中的搜索条件，保留范围和筛选。
 * @returns 旧平铺 description 地址对应的画面搜索；明确结构化备注条件及其他搜索不迁移。
 * 仅用于网页 URL，已有 metadata API 的 description 字段继续按原合同匹配文字。
 */
export const normalizeLegacyDescriptionSearch = (
  input: MetadataSearchDto | SmartSearchDto,
): SmartSearchDto | undefined => {
  if (
    !input ||
    !('description' in input) ||
    typeof input.description !== 'string' ||
    !input.description.trim() ||
    'query' in input ||
    'queryAssetId' in input ||
    input.filter?.description
  ) {
    return;
  }
  const { description, ...rest } = input;
  return { ...rest, query: description };
};
