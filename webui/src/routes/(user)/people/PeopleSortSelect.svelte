<script lang="ts">
  import { t } from 'svelte-i18n';
  import type { PeopleSort } from './people-directory.ts';

  let {
    value,
    onchange,
    similarity = false,
  }: { value: PeopleSort; onchange: (sort: PeopleSort) => void; similarity?: boolean } = $props();
</script>

<select
  aria-label={$t('people')}
  class="shrink-0 rounded-lg border border-gray-200 bg-transparent p-2 text-sm text-primary dark:border-zinc-700 dark:bg-immich-dark-gray"
  {value}
  onchange={(event) => onchange(event.currentTarget.value as PeopleSort)}
>
  <option value="recent">{$t('people_sort_time')}</option><option value="custom">{$t('people_sort_custom')}</option>
  {#if similarity}<option value="similar">{$t('sort_people_by_similarity')}</option>{/if}</select
>
