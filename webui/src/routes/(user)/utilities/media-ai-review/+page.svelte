<script lang="ts">
  import UserPageLayout from '#lib/components/layouts/UserPageLayout.svelte';
  import { authManager } from '#lib/managers/auth-manager.svelte.ts';
  import { createPreloadedQuery } from '#lib/queries/client.ts';
  import {
    getMediaAiCatalogQuery,
    getMediaAiReviewQuery,
    mediaAiReviewSnapshotUrl,
  } from '#lib/queries/media-ai-review.query.ts';
  import { Route } from '#lib/route.ts';
  import { setMediaReviewDraft } from '#lib/utils/media-review-draft.ts';
  import { createQuery } from '@tanstack/svelte-query';
  import { t } from 'svelte-i18n';
  import { goto } from '$app/navigation';
  import { page } from '$app/state';
  import type { PageData } from './$types';
  import MediaAiCatalog from './MediaAiCatalog.svelte';

  /** 由经登录校验的路由提供页面标题。 */
  interface Props {
    data: PageData;
  }

  let { data }: Props = $props();
  const snapshot = createPreloadedQuery(() => getMediaAiReviewQuery(authManager.user.id));
  const catalog = createQuery(() => getMediaAiCatalogQuery(authManager.user.id, 'photo'));
  let frame = $state<HTMLIFrameElement>();
  let showSnapshot = $state(false);
  const uuid = /^[\da-f]{8}(?:-[\da-f]{4}){3}-[\da-f]{12}$/iu;
  const requestedAsset = $derived(page.url.searchParams.get('assetId'));
  const assetId = $derived(requestedAsset && uuid.test(requestedAsset) ? requestedAsset : undefined);
  const showCatalog = $derived(Boolean(catalog.data && !showSnapshot));

  /** 只接受本页沙箱发来的资产动作，导航仍由 Immich 原生路由授权。 */
  function handleReviewMessage(event: MessageEvent) {
    if (!frame || event.source !== frame.contentWindow || event.origin !== 'null') return;
    const payload = event.data;
    if (
      payload?.type !== 'immich-media-review-action' ||
      typeof payload.assetId !== 'string' ||
      !uuid.test(payload.assetId)
    )
      return;
    const { action, assetId } = payload;
    if (action === 'open') {
      setMediaReviewDraft(undefined);
      void goto(Route.viewAsset({ id: assetId }));
    } else if (action === 'ask' || action === 'edit') {
      if (typeof payload.quote !== 'string' || payload.quote.length > 1000) return;
      setMediaReviewDraft({ userId: authManager.user.id, assetId, action, quote: payload.quote });
      void goto(
        action === 'ask' ? Route.viewAsset({ id: assetId }, { review: 'ask' }) : Route.photoEditAdvice(assetId),
      );
    }
  }

  /** 在沙箱加载后定位原片对应条目，允许从原片 AI 面板回到同一条评审。 */
  function selectAsset() {
    if (assetId) {
      frame?.contentWindow?.postMessage({ type: 'immich-media-review-select', assetId }, '*');
    }
  }
</script>

<svelte:window onmessage={handleReviewMessage} />

<UserPageLayout title={data.meta.title} scrollbar={showCatalog}>
  {#if catalog.data && snapshot.data}
    <div class="px-4 pt-4">
      <button
        class="rounded-lg border border-gray-300 px-3 py-2 text-sm dark:border-gray-600"
        type="button"
        onclick={() => (showSnapshot = !showSnapshot)}
      >
        {$t(showSnapshot ? 'media_ai_catalog.browse' : 'media_ai_catalog.snapshot')}
      </button>
    </div>
  {/if}
  {#if showCatalog}
    {#key authManager.user.id}
      <MediaAiCatalog
        userId={authManager.user.id}
        initialAssetId={assetId}
        canRank={catalog.data?.scoreSorting === true}
        canFilterVideo={catalog.data?.videoFiltering === true}
      />
    {/key}
  {:else if snapshot.data}
    <!-- 内容只在沙箱内执行，不共享 Immich 的脚本权限或账户存储。 -->
    <iframe
      bind:this={frame}
      class="block size-full min-h-80 rounded-xl border-0"
      title={data.meta.title}
      sandbox="allow-scripts"
      referrerpolicy="no-referrer"
      src={mediaAiReviewSnapshotUrl()}
      onload={selectAsset}
    ></iframe>
  {:else if catalog.isPending}
    <p class="p-6" role="status">{$t('loading')}</p>
  {:else if catalog.isError}
    <div class="space-y-2 p-6" role="alert">
      <p>{$t('media_ai_catalog.read_error')}</p>
      <button class="underline" type="button" onclick={() => catalog.refetch()}>{$t('retry')}</button>
    </div>
  {:else}
    <p class="p-6 text-sm text-gray-600 dark:text-gray-300">{$t('media_ai_review_unavailable')}</p>
  {/if}
</UserPageLayout>
