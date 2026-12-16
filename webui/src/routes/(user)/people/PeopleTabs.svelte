<script lang="ts">
  import { Route } from '#lib/route.ts';
  import { Icon } from '@immich/ui';
  import { mdiAccountMultipleOutline, mdiGraphOutline } from '@mdi/js';
  import { t } from 'svelte-i18n';
  import { page } from '$app/state';

  let { graph = false }: { graph?: boolean } = $props();
  const search = $derived(page.url.search);
</script>

<nav aria-label={$t('people')}>
  <a href={Route.peopleGraph() + (search === '?view=list' ? '' : search)} aria-current={graph ? 'page' : undefined}>
    <Icon icon={mdiGraphOutline} size="18" />{$t('people_graph.tab')}
  </a>
  <a href={Route.people() + (search || '?view=list')} aria-current={graph ? undefined : 'page'}>
    <Icon icon={mdiAccountMultipleOutline} size="18" />{$t('people_graph.list')}
  </a>
</nav>

<style>
  nav {
    display: flex;
    gap: 1.25rem;
    border-bottom: 1px solid #8292ac35;
  }
  a {
    display: inline-flex;
    align-items: center;
    gap: 0.4rem;
    padding: 0.7rem 0.25rem;
    font-size: 0.9rem;
    font-weight: 600;
    border-bottom: 3px solid transparent;
  }
  a:hover,
  a[aria-current] {
    color: light-dark(#215db9, #a2c7ff);
  }
  a[aria-current] {
    border-bottom-color: currentColor;
  }
</style>
