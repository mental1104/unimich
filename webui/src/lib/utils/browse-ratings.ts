export const defaultRatings = [5, 4, 3, null];

// 显式传全选，避免随机抽样沿用旧客户端默认的推荐星级。
export function encodeRatings(ratings: (number | null)[]) {
  return ratings
    .map((value) => value ?? 0)
    .sort((a, b) => b - a)
    .join(',');
}

export function decodeRatings(value: string | null) {
  if (!value || !/^[0-5](,[0-5]){0,5}$/.test(value)) return defaultRatings;
  const ratings = value.split(',').map((n) => Number(n) || null);
  return new Set(ratings).size === ratings.length ? ratings : defaultRatings;
}
