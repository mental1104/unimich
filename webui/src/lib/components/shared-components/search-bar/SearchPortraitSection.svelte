<script lang="ts">
  import { searchManager } from '#lib/managers/search-manager.svelte.ts';
  import { positions } from '#lib/utils/portrait-positions.ts';
  import { portraitLabels } from '#lib/utils/search-presets.ts';
  import { t } from 'svelte-i18n';

  function toggle(key: 'forkShot' | 'forkPlacement', value: string) {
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
    {#each ['close', 'waist', 'full'] as shot (shot)}{@render option('forkShot', shot)}{/each}
  </div>
  <div
    class="grid grid-cols-3 gap-1 rounded-2xl bg-subtle p-1"
    role="group"
    aria-label={$t('photography_research.fields.placement')}
  >
    {#each positions as pos (pos)}{@render option('forkPlacement', pos)}{/each}
  </div>
</div>
