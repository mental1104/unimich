<script lang="ts">
  import { authManager } from '#lib/managers/auth-manager.svelte.ts';
  import { queryClient } from '#lib/queries/client.ts';
  import { Route } from '#lib/route.ts';
  import { getAssetMediaUrl } from '#lib/utils.ts';
  import { AssetMediaSize } from '@immich/sdk';
  import { Icon } from '@immich/ui';
  import { mdiArrowRight } from '@mdi/js';
  import { createQuery } from '@tanstack/svelte-query';
  import { t } from 'svelte-i18n';
  import { featured } from './featured.ts';

  const snow = createQuery(
    () => featured(authManager.user.id, 'snow'),
    () => queryClient,
  );
  const landscapes = $derived(
    snow.data?.items.filter((item) => item.analysis && item.analysis.width >= item.analysis.height) ?? [],
  );
  const covers = $derived(landscapes.length > 0 ? landscapes : (snow.data?.items ?? []));
  const cover = $derived(covers[Math.floor(Date.now() / 86_400_000) % Math.max(1, covers.length)]);
</script>

<a
  href={Route.photography()}
  data-testid="explore-photography"
  class="group relative isolate flex min-h-[clamp(320px,55vh,660px)] items-end overflow-hidden rounded-2xl bg-linear-to-br from-slate-500 to-slate-950 p-7 text-white sm:p-12 lg:p-16"
>
  {#if cover}
    <img
      class="absolute inset-0 -z-20 size-full object-cover motion-safe:transition-transform motion-safe:duration-700 motion-safe:group-hover:scale-[1.025]"
      alt=""
      src={getAssetMediaUrl({ id: cover.id, cacheKey: cover.version, size: AssetMediaSize.Preview })}
      onerror={(event) => event.currentTarget.setAttribute('hidden', '')}
    />
  {/if}
  <div class="absolute inset-0 -z-10 bg-linear-to-t from-black/80 via-black/15 to-transparent"></div>
  <div>
    <h2 class="text-4xl font-semibold tracking-tight sm:text-5xl">{$t('photography_research.entry')}</h2>
    <p class="mt-4 max-w-md text-sm text-white/90 sm:text-base">{$t('photography_research.entry_hint')}</p>
    <span
      class="mt-7 inline-flex items-center gap-4 rounded-full bg-white px-5 py-3 text-sm font-semibold text-neutral-950"
      >{$t('photography_research.discover')} <Icon icon={mdiArrowRight} size="18" /></span
    >
  </div>
</a>
