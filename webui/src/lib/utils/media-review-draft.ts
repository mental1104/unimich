/** 从审阅台转入照片页或后期工作台的一次性草稿。 */
type ReviewDraft = { userId: string; assetId: string; action: 'ask' | 'edit'; quote: string };

let pending: ReviewDraft | undefined;

/** @param draft 当前标签页的审阅草稿，避免把私有评语放进地址和浏览器历史。 */
export function setMediaReviewDraft(draft: ReviewDraft | undefined) {
  pending = draft;
}

/** @param userId 当前账号。@param assetId 当前照片。@param action 当前页面。@returns 匹配后取走的草稿。 */
export function takeMediaReviewDraft(userId: string, assetId: string, action: ReviewDraft['action']) {
  if (pending?.userId !== userId || pending.assetId !== assetId || pending.action !== action) return;
  const quote = pending.quote;
  pending = undefined;
  return quote;
}
