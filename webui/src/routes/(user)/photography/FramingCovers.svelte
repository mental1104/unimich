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
  <div class="mx-auto mt-4 grid max-w-[1500px] grid-cols-2 gap-2 px-2 md:gap-4 md:px-4">
    {#each framingTopics as topic (topic)}
      {const entry = $derived(covers[topic])}
      {#if entry}
        <a
          class="group relative isolate block aspect-4/5 max-h-[430px] w-full overflow-hidden rounded-2xl bg-neutral-800 text-white sm:aspect-video"
          href={Route.photography(topic)}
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
