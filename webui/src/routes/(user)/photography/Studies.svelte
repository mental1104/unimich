<script lang="ts">
  import { authManager } from '#lib/managers/auth-manager.svelte.ts';
  import { Route } from '#lib/route.ts';
  import { t } from 'svelte-i18n';
  import { page } from '$app/state';
  import PhotographyInsights from './PhotographyInsights.svelte';
  import ThemeSummary from './ThemeSummary.svelte';
  import TopicStudy from './TopicStudy.svelte';

  const themes = ['portrait', 'lighting', 'subjects', 'snow', 'scenes', 'analysis'] as const;
  const selected = $derived(page.url.searchParams.get('theme'));
  const active = $derived(
    page.params.assetId
      ? 'themes'
      : (themes.find((name) => name === selected) ??
          (page.url.pathname === Route.explore() && selected ? 'themes' : 'portrait')),
  );
</script>

<nav
  class="mx-auto mb-5 flex max-w-[1280px] flex-wrap gap-1 px-2 text-sm md:px-4"
  aria-label={$t('photography_research.entry')}
>
  {#each themes as theme (theme)}
    <a
      class="rounded-full px-4 py-2 hover:bg-subtle aria-[current=page]:bg-primary/10 aria-[current=page]:font-semibold aria-[current=page]:text-primary"
      data-testid={theme === 'portrait' ? 'explore-photography' : 'review-' + theme}
      aria-current={theme === active ? 'page' : undefined}
      href={Route.photography(theme === 'portrait' ? undefined : theme)}
    >
      {theme === 'portrait'
        ? $t('photoStudy.portrait')
        : theme === 'analysis'
          ? $t('photoStudy.archive')
          : theme === 'snow'
            ? $t('framing.snow')
            : theme === 'scenes'
              ? $t('scene_stacks')
              : $t(`photography.${theme}`)}</a
    >
  {/each}
  <a
    class="rounded-full px-4 py-2 hover:bg-subtle aria-[current=page]:bg-primary/10 aria-[current=page]:font-semibold aria-[current=page]:text-primary"
    aria-current={active === 'themes' ? 'page' : undefined}
    href={Route.explore('all')}>{$t('photoStudy.themes')}</a
  >
</nav>
{#key authManager.user.id + page.url.search}
  {#if active === 'themes'}<ThemeSummary />
  {:else if active === 'portrait'}<PhotographyInsights
      portrait
    />{:else if active === 'lighting' || active === 'analysis'}<PhotographyInsights />
  {:else}
    <TopicStudy topic={active} owner={authManager.user.id} />
  {/if}
{/key}
