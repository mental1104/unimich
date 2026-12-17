<script lang="ts" module>
  import { MediaQuery } from 'svelte/reactivity';

  export const inlinePeopleTabs = new MediaQuery('min-width: 1280px');
</script>

<script lang="ts">
  import { Route } from '#lib/route.ts';
  import { Icon } from '@immich/ui';
  import { mdiAccountMultipleOutline, mdiGraphOutline } from '@mdi/js';
  import { t } from 'svelte-i18n';
  import { page } from '$app/state';

  let { graph = false }: { graph?: boolean } = $props();
  const search = $derived(page.url.search);
</script>

<nav class="section-tabs shrink-0 whitespace-nowrap max-xl:mb-2" aria-label={$t('people')}>
  <a
    class="section-tab"
    href={Route.peopleGraph() + (search === '?view=list' ? '' : search)}
    aria-current={graph ? 'page' : undefined}
  >
    <Icon icon={mdiGraphOutline} size="18" />{$t('people_graph.tab')}
  </a>
  <a class="section-tab" href={Route.people() + (search || '?view=list')} aria-current={graph ? undefined : 'page'}>
    <Icon icon={mdiAccountMultipleOutline} size="18" />{$t('people_graph.list')}
  </a>
</nav>
