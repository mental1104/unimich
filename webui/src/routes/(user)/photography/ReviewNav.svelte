<script lang="ts">
  import { reviewTopics, type ReviewTopic } from '#lib/components/asset-viewer/photography.ts';
  import { Route } from '#lib/route.ts';
  import { t } from 'svelte-i18n';

  let { active }: { active?: ReviewTopic | 'analysis' } = $props();
</script>

<nav
  aria-label={$t('photography.title')}
  class="mx-auto mb-5 flex max-w-[1500px] gap-5 overflow-x-auto px-2 text-sm whitespace-nowrap md:gap-8 md:px-4"
>
  <a href={Route.photography('discovery')} aria-current={active ? undefined : 'page'}
    >{$t('photography_research.discover')}</a
  >
  {#each reviewTopics as topic (topic)}
    <a
      href={Route.photography(topic)}
      data-testid={'review-' + topic}
      aria-current={active === topic ? 'page' : undefined}>{$t(`photography.${topic}`)}</a
    >
  {/each}
  <a
    href={Route.photography('analysis')}
    data-testid="review-analysis"
    aria-current={active === 'analysis' ? 'page' : undefined}>{$t('photography_research.analysis')}</a
  >
</nav>

<style>
  a {
    padding: 0.85rem 0;
    border-bottom: 2px solid transparent;
    opacity: 0.74;
  }
  a:hover,
  a[aria-current] {
    opacity: 1;
  }
  a[aria-current] {
    border-color: currentColor;
    font-weight: 600;
  }
</style>
