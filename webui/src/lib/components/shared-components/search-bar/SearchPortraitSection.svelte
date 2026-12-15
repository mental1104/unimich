<script lang="ts">
  import { searchManager } from '#lib/managers/search-manager.svelte.ts';
  import { pointModes } from '#lib/utils/portrait-patterns.ts';
  import { portraitLabels } from '#lib/utils/search-presets.ts';
  import { t, type Translations } from 'svelte-i18n';

  const scenic = (s: string) => ['group', 'staffage', 'environment'].includes(s);
  const points = $derived(
    searchManager.filter.forkShot?.some((s) => scenic(s)) ||
      searchManager.filter.forkPlacement?.some((v) => v.startsWith('point')),
  );
  let mode = $state(0);
  const positions = $derived(
    points ? pointModes[mode].keys : ['axisLeft', 'axisCenter', 'axisRight', 'axisLeftOn', 'axisRightOn', 'axisOther'],
  );
  function toggle(key: 'forkShot' | 'forkPlacement', value: string) {
    if (key === 'forkShot' && !!points !== scenic(value)) {
      searchManager.filter.forkPlacement = undefined;
      searchManager.filter.forkShot = undefined;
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
  {#if points}
    <div class="flex gap-2">
      {#each pointModes as m, i (m.name)}
        <button
          type="button"
          class="min-h-10 border-b-2 border-transparent px-2 text-sm aria-pressed:border-primary aria-pressed:text-primary"
          aria-pressed={mode === i}
          onclick={() => (mode = i)}
          >{$t(
            ('photoStudy.' + m.name) as Translations,
          )}{#if m.keys.some((k) => searchManager.filter.forkPlacement?.includes(k))}
            •{/if}</button
        >
      {/each}
    </div>
  {/if}
  <div
    class="grid grid-cols-2 gap-1 rounded-2xl bg-subtle p-1 sm:grid-cols-3"
    role="group"
    aria-label={$t('photography_research.fields.placement')}
  >
    {#each positions as pos (pos)}{@render option('forkPlacement', pos)}{/each}
  </div>
</div>
