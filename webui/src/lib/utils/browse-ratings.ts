export const ratingOptions = [5, 4, 3, 2, 1, null];
export const defaultRatings = [5, 4, 3, null];

// 显式传全选，避免随机抽样沿用旧客户端默认的推荐星级。
export function encodeRatings(ratings: (number | null)[]) {
  return (ratings.length > 0 ? ratings : ratingOptions)
    .map((value) => value ?? 0)
    .sort((a, b) => b - a)
    .join(',');
}

export function decodeRatings(value: string | null) {
  // 人物页 URL 区分手动清空与显式全选，API 均查询全部星级。
  if (value === 'all') return [];
  if (!value || !/^[0-5](,[0-5]){0,5}$/.test(value)) return defaultRatings;
  const ratings = value.split(',').map((n) => Number(n) || null);
  return new Set(ratings).size === ratings.length ? ratings : defaultRatings;
}
