<script lang="ts">
  import Portal from '#lib/elements/Portal.svelte';
  import { assetCacheManager } from '#lib/managers/AssetCacheManager.svelte.ts';
  import { assetMultiSelectManager } from '#lib/managers/asset-multi-select-manager.svelte.ts';
  import { authManager } from '#lib/managers/auth-manager.svelte.ts';
  import type { TimelineAsset } from '#lib/managers/timeline-manager/types.ts';
  import { saveAssetRating } from '#lib/queries/asset.query.ts';
  import {
    getAssetBulkContextMenuActions,
    getAssetContextMenuActions,
    type AssetMenuItem,
  } from '#lib/services/asset-context-menu.service.ts';
  import { timelineAction } from '#lib/services/asset.service.ts';
  import { deleteAssets, type OnDelete, type OnUndoDelete } from '#lib/utils/actions.ts';
  import { handleError } from '#lib/utils/handle-error.ts';
  import type { AlbumResponseDto } from '@immich/sdk';
  import { Icon, Text } from '@immich/ui';
  import { mdiCheck, mdiChevronRight, mdiStar, mdiStarOutline } from '@mdi/js';
  import { DropdownMenu } from 'bits-ui';
  import { onDestroy } from 'svelte';
  import { t } from 'svelte-i18n';

  /** 时间线与图库共用的右键入口；album只表示当前相簿，不推断其他相簿归属。 */
  interface Props {
    onAssetDelete: OnDelete;
    onUndoDelete?: OnUndoDelete | undefined;
    album?: AlbumResponseDto;
    onSetCover?: (assetId: string) => Promise<void>;
    onSetPortrait?: (assetId: string) => Promise<void>;
  }
  let { album, onSetCover, onSetPortrait, onAssetDelete, onUndoDelete }: Props = $props();

  // 只移入回收站，成功后仅移除本次命中的选择，保留右键目标之外的勾选。
  const onTrash = (assets: TimelineAsset[]) =>
    deleteAssets(
      false,
      (ids) => {
        for (const id of ids) assetMultiSelectManager.removeAssetFromMultiselectGroup(id);
        if (assetMultiSelectManager.assets.length === 0) assetMultiSelectManager.clear();
        onAssetDelete(ids);
      },
      assets,
      onUndoDelete,
    );
  let anchor: HTMLDivElement | undefined = $state();
  let menu = $state.raw<AssetMenuItem[]>([]);
  const panel =
    'z-70 flex max-h-[calc(100dvh-16px)] flex-col gap-1 overflow-y-auto rounded-xl border bg-light-100 p-1 shadow-md outline-none dark:border-light-300';
  const row =
    'flex cursor-pointer items-center gap-1 rounded-lg p-1 outline-none select-none data-highlighted:bg-light-200';

  const ratingHintId = $props.id();
  let lastRating = $state<number>();
  const ratingKey = () => `immich.last-rating.${authManager.user.id}`;

  function readLastRating() {
    try {
      const value = Number(localStorage.getItem(ratingKey()));
      return Number.isSafeInteger(value) && value >= 1 && value <= 5 ? value : undefined;
    } catch {
      return undefined;
    }
  }

  async function rate(item: Extract<AssetMenuItem, { assetIds: string[] }>, rating: number | null) {
    if (item.isCurrent && !item.isCurrent()) return;
    const key = ratingKey();
    try {
      await saveAssetRating(item.assetIds, rating);
    } catch (error) {
      handleError(error, $t('errors.unable_to_set_rating'));
      return;
    }
    // 清除评分不覆盖最近一次成功保存的星级。
    if (rating !== null) {
      try {
        localStorage.setItem(key, String(rating));
      } catch {
        // 浏览器禁用存储时仍可使用子菜单评分。
      }
    }
  }

  let pending: AbortController | undefined;

  // 从加载照片到菜单关闭，Escape 只应取消本次菜单操作。
  export function isActive() {
    return pending !== undefined || menu.length > 0;
  }

  // 离开页面或进入专用选择器后，尚未完成的读取不能再弹出旧照片菜单。
  onDestroy(() => pending?.abort());

  /**
  在鼠标位置打开菜单；命中多选集合时操作整组，其他情况操作单张，不改变既有选择。
  @param event 当前缩略图的contextmenu事件；触摸长按保留原行为。
  @param asset 右键命中的单张时间线资产快照。
  @returns 菜单关闭或读取被取消时完成；读取失败显示现有错误提示。
  */
  export async function show(event: MouseEvent, asset: TimelineAsset): Promise<void> {
    if (
      !anchor ||
      !authManager.authenticated ||
      authManager.isSharedLink ||
      (event instanceof PointerEvent && event.pointerType === 'touch')
    )
      return;
    event.preventDefault();
    event.stopPropagation();
    pending?.abort();
    const request = new AbortController();
    pending = request;
    const rect = (event.currentTarget as HTMLElement).getBoundingClientRect();
    const x = event.clientX || rect.left;
    const y = event.clientY || rect.top;
    // 读取期间点别处、滚动或按Escape就取消展示，避免慢请求稍后重新打开菜单。
    const cancel = () => request.abort();
    document.addEventListener('pointerdown', cancel, { capture: true, signal: request.signal });
    // 只响应用户滚动手势；缩略图获得焦点导致的自动滚动不能取消这次右键。
    document.addEventListener('wheel', cancel, { capture: true, passive: true, signal: request.signal });
    document.addEventListener(
      'keydown',
      (event) => {
        if (event.key === 'Escape') cancel();
      },
      { signal: request.signal },
    );
    try {
      const bulk = assetMultiSelectManager.assets.length > 1 && assetMultiSelectManager.hasSelectedAsset(asset.id);
      // 批量只使用当前选择快照；单张继续读取完整资产以沿用现有权限和菜单。
      const items = bulk
        ? getAssetBulkContextMenuActions($t, onTrash, album)
        : getAssetContextMenuActions(
            $t,
            await assetCacheManager.getAsset({ id: asset.id }),
            onTrash,
            album,
            onSetPortrait,
            onSetCover,
          );
      if (bulk) {
        const locate = timelineAction($t, asset);
        if (locate.$if()) items.unshift(locate);
      }
      if (request.signal.aborted || !anchor.isConnected) return;
      request.abort();
      if (items.length === 0) return;
      anchor.style.left = `${x}px`;
      anchor.style.top = `${y}px`;
      lastRating = readLastRating();
      menu = items;
    } catch (error) {
      if (!request.signal.aborted) handleError(error, $t('error_retrieving_asset_information'));
    } finally {
      request.abort();
      if (pending === request) pending = undefined;
    }
  }
</script>

<Portal><div bind:this={anchor} class="pointer-events-none fixed size-0"></div></Portal>

{#snippet label(item: AssetMenuItem)}
  {#if item.icon}<Icon icon={item.icon} class="m-2 shrink-0" />{/if}
  <Text class="grow text-start font-medium" size="medium">{item.title}</Text>
{/snippet}

{#if anchor && menu.length > 0}
  <DropdownMenu.Root
    open
    onOpenChange={(open) => {
      if (!open) menu = [];
    }}
  >
    <DropdownMenu.Portal>
      <DropdownMenu.Content
        customAnchor={anchor}
        side="bottom"
        align="start"
        collisionPadding={8}
        aria-label={$t('actions')}
        class={`${panel} w-3xs`}
      >
        {#each menu as item (item.title)}
          {#if 'assetIds' in item}
            <DropdownMenu.Sub>
              <DropdownMenu.SubTrigger
                textValue={item.title}
                aria-label={item.title}
                aria-describedby={lastRating ? ratingHintId : undefined}
                onclick={(event) => {
                  // 方向键也会触发合成点击，保留键盘展开子菜单的行为。
                  if (!lastRating || event.detail === 0) return;
                  event.preventDefault();
                  menu = [];
                  void rate(item, lastRating);
                }}
                class={`${row} data-[state=open]:bg-light-200`}
              >
                {@render label(item)}
                {#if lastRating}
                  <span id={ratingHintId} class="sr-only">{$t('rating_count', { values: { count: lastRating } })}</span>
                  <span class="flex items-center gap-0.5 text-sm font-medium text-primary">
                    {lastRating}<Icon icon={mdiStar} size="16" />
                  </span>
                {/if}
                <Icon icon={mdiChevronRight} class="me-2" />
              </DropdownMenu.SubTrigger>
              <DropdownMenu.Portal>
                <DropdownMenu.SubContent
                  align="start"
                  sideOffset={4}
                  collisionPadding={8}
                  aria-label={item.title}
                  class={`${panel} min-w-40`}
                >
                  {#each [5, 4, 3, 2, 1, null] as rating (rating)}
                    {const name = $t('rating_count', { values: { count: rating ?? 0 } })}
                    <DropdownMenu.Item
                      aria-label={name}
                      textValue={name}
                      class={`${row} h-9 px-3`}
                      onSelect={() => rate(item, rating)}
                    >
                      {#if rating}
                        <span class="flex text-primary">
                          {#each [1, 2, 3, 4, 5] as star (star)}
                            <Icon icon={star <= rating ? mdiStar : mdiStarOutline} size="18" />
                          {/each}
                        </span>
                      {:else}
                        <Text size="medium">{name}</Text>
                      {/if}
                      {#if item.currentRating === rating}<Icon icon={mdiCheck} class="ms-auto" />{/if}
                    </DropdownMenu.Item>
                  {/each}
                </DropdownMenu.SubContent>
              </DropdownMenu.Portal>
            </DropdownMenu.Sub>
          {:else}
            <DropdownMenu.Item
              textValue={item.title}
              class={row}
              onSelect={(event) => item.onAction({ action: item, event })}
            >
              {@render label(item)}
            </DropdownMenu.Item>
          {/if}
        {/each}
      </DropdownMenu.Content>
    </DropdownMenu.Portal>
  </DropdownMenu.Root>
{/if}
