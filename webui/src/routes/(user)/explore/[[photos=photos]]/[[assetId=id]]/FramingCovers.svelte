<script lang="ts">
  import { authManager } from '#lib/managers/auth-manager.svelte.ts';
  import { queryClient } from '#lib/queries/client.ts';
  import { framingTopics, getFramingCoverQuery } from '#lib/queries/framing.query.ts';
  import { Route } from '#lib/route.ts';
  import { getAssetMediaUrl } from '#lib/utils.ts';
  import { AssetMediaSize } from '@immich/sdk';
  import { Icon } from '@immich/ui';
  import { mdiGrid } from '@mdi/js';
  import { createQuery } from '@tanstack/svelte-query';
  import { t } from 'svelte-i18n';

  const snow = createQuery(
    () => getFramingCoverQuery(authManager.user.id, 'snow'),
    () => queryClient,
  );
  const portrait = createQuery(
    () => getFramingCoverQuery(authManager.user.id, 'portrait'),
    () => queryClient,
  );
  const covers = $derived({ snow: snow.data?.items[0], portrait: portrait.data?.items[0] });
</script>

{#if covers.snow || covers.portrait}
  <div class="topic-covers">
    {#each framingTopics as topic (topic)}
      {const entry = $derived(covers[topic])}
      {#if entry}
        <a
          class="group relative isolate block overflow-hidden rounded-2xl bg-neutral-800 text-white"
          href={Route.explore(topic)}
        >
          <img
            alt=""
            class="absolute inset-0 size-full object-cover group-hover:scale-105 motion-safe:transition-transform motion-safe:duration-500"
            src={getAssetMediaUrl({ id: entry.id, cacheKey: entry.version, size: AssetMediaSize.Preview })}
          />
          <div
            class="absolute inset-0 flex flex-col justify-end bg-linear-to-t from-black/80 via-black/15 to-transparent p-4 md:p-6"
          >
            <span class="flex items-center gap-1.5 text-xs text-white/90"
              ><Icon icon={mdiGrid} size="15" />{$t('composition_review.title')}</span
            >
            <h2 class="mt-1 text-xl font-semibold tracking-wide md:text-3xl">{$t(`framing.${topic}`)}</h2>
          </div>
        </a>
      {/if}
    {/each}
  </div>
{/if}

<style>
  .topic-covers {
    display: grid;
    grid-column: 1 / -1;
    grid-auto-flow: column;
    grid-auto-columns: 1fr;
    gap: clamp(8px, 1.2cqw, 18px);
  }
  @container (min-width: 760px) {
    .topic-covers {
      grid-column: span 1;
      grid-row: span 2;
      grid-auto-flow: row;
      grid-auto-rows: 1fr;
    }
  }
</style>
