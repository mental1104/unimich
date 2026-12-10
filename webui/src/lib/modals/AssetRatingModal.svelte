<script lang="ts">
  import StarRating, { type Rating } from '#lib/elements/StarRating.svelte';
  import { assetCacheManager } from '#lib/managers/AssetCacheManager.svelte.ts';
  import { eventManager } from '#lib/managers/event-manager.svelte.ts';
  import { handleError } from '#lib/utils/handle-error.ts';
  import { updateAsset, updateAssets } from '@immich/sdk';
  import { Button, FormModal } from '@immich/ui';
  import { mdiStarOutline } from '@mdi/js';
  import { t } from 'svelte-i18n';

  /** 右键评分确认框；目标固定为打开时的资产快照，不读取之后变化的全局选择。 */
  interface Props {
    /** 已核验归属的非空资产ID集合；单张走单张接口，多张走原批量接口。 */
    assetIds: string[];
    /** 单张当前评分；多张未加载完整信息时不推断共同评分。 */
    initialRating?: number | null;
    /** 保存成功返回true，取消返回false；请求失败保持弹窗以便重试。 */
    onClose: (saved: boolean) => void;
  }

  let { assetIds, initialRating = null, onClose }: Props = $props();
  let rating: Rating = $state(
    initialRating !== null && [-1, 1, 2, 3, 4, 5].includes(initialRating) ? (initialRating as Rating) : null,
  );
  let changed = $state(false);

  /** @param value 用户明确选择的1–5星或清除值null；仅修改草稿，确认前不提交请求。 */
  const selectRating = (value: Rating) => {
    rating = value;
    changed = true;
  };

  /** 提交固定资产集合的评分；成功后失效详情缓存，单张同时发送既有更新事件；失败保留草稿。 */
  const onSubmit = async () => {
    if (!changed || assetIds.length === 0) return;
    try {
      if (assetIds.length === 1) {
        const asset = await updateAsset({ id: assetIds[0], updateAssetDto: { rating } });
        eventManager.emit('AssetUpdate', asset);
      } else {
        await updateAssets({ assetBulkUpdateDto: { ids: assetIds, rating } });
        for (const id of assetIds) assetCacheManager.invalidateAsset(id);
      }
      onClose(true);
    } catch (error) {
      handleError(error, $t('errors.unable_to_set_rating'));
    }
  };
</script>

<FormModal
  title={$t('rate_asset')}
  icon={mdiStarOutline}
  size="small"
  onClose={() => onClose(false)}
  {onSubmit}
  submitText={$t('confirm')}
  disabled={!changed}
>
  <div class="my-4 flex flex-col items-start gap-4">
    <p>{$t('assets_count', { values: { count: assetIds.length } })}</p>
    <StarRating {rating} onRating={selectRating} />
    {#if rating === null}
      <Button variant="ghost" onclick={() => selectRating(null)}>{$t('rating_clear')}</Button>
    {/if}
  </div>
</FormModal>
