<script lang="ts">
  import { searchManager } from '#lib/managers/search-manager.svelte.ts';
  import { pointModes } from '#lib/utils/portrait-patterns.ts';
  import { portraitLabels } from '#lib/utils/search-presets.ts';
  import { t, type Translations } from 'svelte-i18n';

  const scenic = (s: string) => ['group', 'staffage', 'environment'].includes(s);

  const tabs = [
    {
      name: 'axisMode',
      keys: ['axisLeft', 'axisCenter', 'axisRight', 'axisLeftOn', 'axisRightOn', 'axisOther', 'farLeft', 'farRight'],
    },
    ...pointModes,
    { name: 'gold', keys: ['gold0', 'gold1', 'cross0', 'cross1', 'cross2', 'cross3'] },
    { name: 'grid', keys: Array.from({ length: 9 }, (_, i) => 'grid' + i) },
    { name: 'heat', keys: Array.from({ length: 100 }, (_, i) => 'heat' + i) },
  ];
  let mode = $state('');
  const active = $derived(
    tabs.find((m) => m.name === mode) ??
      tabs.find((m) => m.keys.some((k) => searchManager.filter.forkPlacement?.includes(k))) ??
      tabs[0],
  );
  function toggle(key: 'forkShot' | 'forkPlacement', value: string) {
    if (key === 'forkShot') {
      const previous = searchManager.filter.forkShot?.[0];
      if (previous && scenic(previous) !== scenic(value)) {
        searchManager.filter.forkShot = undefined;
        searchManager.filter.forkPlacement = searchManager.filter.forkPlacement?.filter(
          (k) => !k.startsWith(scenic(value) ? 'axis' : 'point'),
        );
        if (!searchManager.filter.forkPlacement?.length) searchManager.filter.forkPlacement = undefined;
      }
      mode = scenic(value) ? 'crossings' : 'axisMode';
    }
    const current = searchManager.filter[key] ?? [];
    const next = current.includes(value) ? current.filter((v) => v !== value) : [...current, value];
    searchManager.filter[key] = next.length > 0 ? next : undefined;
  }
</script>

{#snippet option(key: 'forkShot' | 'forkPlacement', value: string)}
  <button
    type="button"
    class="min-h-11 rounded-xl border border-subtle px-3 text-sm transition-colors hover:bg-subtle aria-pressed:border-primary aria-pressed:bg-primary aria-pressed:text-white"
    aria-pressed={searchManager.filter[key]?.includes(value) ?? false}
    onclick={() => toggle(key, value)}>{portraitLabels(key, [value], $t)}</button
  >
{/snippet}
<div class="grid max-w-md gap-3">
  <p class="text-xs opacity-70">{$t('photoStudy.searchHint')}</p>
  <div class="grid grid-cols-3 gap-2" role="group" aria-label={$t('photoStudy.shot')}>
    {#each ['close', 'waist', 'full', 'environment', 'staffage', 'group'] as shot (shot)}{@render option(
        'forkShot',
        shot,
      )}{/each}
  </div>

  <div class="flex flex-wrap gap-1">
    {#each tabs as m (m.name)}
      <button
        type="button"
        class="min-h-10 border-b-2 border-transparent px-2 text-sm aria-pressed:border-primary aria-pressed:text-primary"
        aria-pressed={active.name === m.name}
        onclick={() => (mode = m.name)}
        >{$t(
          ('photoStudy.' + m.name) as Translations,
        )}{#if m.keys.some((k) => searchManager.filter.forkPlacement?.includes(k))}
          •{/if}</button
      >
    {/each}
  </div>
  <div
    class={'grid gap-1 rounded-2xl bg-subtle p-1 ' +
      (active.name === 'heat' ? 'grid-cols-10' : active.name === 'grid' ? 'grid-cols-3' : 'grid-cols-2 sm:grid-cols-3')}
    role="group"
    aria-label={$t('photography_research.fields.placement')}
  >
    {#each active.keys as pos, i (pos)}
      {#if active.name === 'heat' || active.name === 'grid'}
        <button
          type="button"
          title={portraitLabels('forkPlacement', [pos], $t)}
          aria-label={portraitLabels('forkPlacement', [pos], $t)}
          aria-pressed={searchManager.filter.forkPlacement?.includes(pos) ?? false}
          class="aspect-square rounded-md border border-subtle text-xs hover:border-primary aria-pressed:bg-primary aria-pressed:text-white"
          onclick={() => toggle('forkPlacement', pos)}>{active.name === 'grid' ? i + 1 : ''}</button
        >
      {:else}{@render option('forkPlacement', pos)}{/if}{/each}
  </div>
</div>
