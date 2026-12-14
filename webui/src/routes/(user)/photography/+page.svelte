<script lang="ts">
  import { reviewTopics } from '#lib/components/asset-viewer/photography.ts';
  import UserPageLayout from '#lib/components/layouts/UserPageLayout.svelte';
  import { authManager } from '#lib/managers/auth-manager.svelte.ts';
  import { framingTopics } from '#lib/queries/framing.query.ts';
  import { Route } from '#lib/route.ts';
  import { Icon } from '@immich/ui';
  import { mdiArrowLeft } from '@mdi/js';
  import { t } from 'svelte-i18n';
  import { page } from '$app/state';
  import FramingCovers from './FramingCovers.svelte';
  import FramingGallery from './FramingGallery.svelte';
  import ReviewGallery from './ReviewGallery.svelte';
  import ReviewNav from './ReviewNav.svelte';

  const selected = $derived(page.url.searchParams.get('theme'));
  const review = $derived(reviewTopics.find((name) => name === selected));
  const topic = $derived(framingTopics.find((name) => name === selected));
</script>

<UserPageLayout title={topic ? $t(`framing.${topic}`) : review ? $t(`photography.${review}`) : $t('photography.title')}>
  {#snippet buttons()}
    {#if review || topic}
      <a href={Route.photography()} class="flex items-center gap-2 rounded-full px-3 py-2 text-primary hover:bg-subtle">
        <Icon icon={mdiArrowLeft} size="20" />{$t('photography.title')}
      </a>
    {/if}
  {/snippet}
  {#if review}
    <ReviewNav active={review} />
    {#key review + authManager.user.id}<ReviewGallery topic={review} />{/key}
  {:else if topic}
    {#key topic + authManager.user.id}<FramingGallery {topic} />{/key}
  {:else}
    <div class="pt-3">
      <ReviewNav />
      <FramingCovers />
    </div>
  {/if}
</UserPageLayout>
