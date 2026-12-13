<script lang="ts">
  import { Icon } from '@immich/ui';
  import {
    mdiChartBubble,
    mdiCityVariantOutline,
    mdiFire,
    mdiFitToScreenOutline,
    mdiImageMultipleOutline,
    mdiImageOutline,
    mdiMapMarkerPlusOutline,
    mdiTuneVariant,
  } from '@mdi/js';
  import { t } from 'svelte-i18n';
  import { Control } from 'svelte-maplibre';
  import type { MapMode } from './types.ts';

  interface Props {
    mode: MapMode;
    onSettings: () => void;
    onGeoFill?: () => void;
    onArea: () => void;
    onFit: () => void;
    filtering: boolean;
    active: boolean;
    showLegend: boolean;
  }

  let { mode = $bindable(), onSettings, onGeoFill, onArea, onFit, filtering, active, showLegend }: Props = $props();
  const modes = [
    { id: 'photos', icon: mdiImageOutline, title: 'photos' },
    { id: 'counts', icon: mdiChartBubble, title: 'map_count_mode' },
    { id: 'heat', icon: mdiFire, title: 'map_heat_mode' },
    { id: 'city', icon: mdiCityVariantOutline, title: 'city' },
  ] as const;
</script>

<Control position="top-left">
  <div class="glass toolbar">
    {#each modes as option (option.id)}
      <button
        type="button"
        title={$t(option.title)}
        aria-label={$t(option.title)}
        aria-pressed={mode === option.id}
        onclick={() => (mode = option.id)}
      >
        <Icon icon={option.icon} size="19" />
        <span>{$t(option.title)}</span>
      </button>
    {/each}
    {#if onGeoFill}
      <button type="button" title={$t('geo_fill')} aria-label={$t('geo_fill')} onclick={onGeoFill}>
        <Icon icon={mdiMapMarkerPlusOutline} size="19" />
        <span>{$t('geo_fill')}</span>
      </button>
    {/if}
    <div class="separator"></div>
    <button
      type="button"
      class:filtering
      title={$t('map_settings')}
      aria-label={$t('map_settings')}
      onclick={onSettings}
    >
      <Icon icon={mdiTuneVariant} size="20" />
    </button>
  </div>
  {#if showLegend}
    <div class="glass legend">
      {$t('map_density_low')}
      <div></div>
      {$t('map_density_high')}
    </div>
  {/if}
</Control>
<Control position="bottom-right">
  <div class="glass actions">
    <button type="button" title={$t('map_fit_photos')} aria-label={$t('map_fit_photos')} onclick={onFit}>
      <Icon icon={mdiFitToScreenOutline} size="21" />
    </button>
    <div class="separator"></div>
    <button
      type="button"
      title={$t('show_photos_in_area')}
      aria-label={$t('show_photos_in_area')}
      aria-pressed={active}
      onclick={onArea}
    >
      <Icon icon={mdiImageMultipleOutline} size="20" />
      <span>{$t('show_photos_in_area')}</span>
    </button>
  </div>
</Control>

<style>
  .glass {
    display: flex;
    width: max-content;
    padding: 4px;
    gap: 2px;
    align-items: center;
    background: var(--map-glass);
    backdrop-filter: blur(18px);
    color: var(--map-ink);
    border-radius: 16px;
    box-shadow: var(--map-shadow);
    font:
      550 13px/1.2 system-ui,
      sans-serif;
  }
  .actions {
    margin-bottom: 2px;
  }
  button {
    height: 36px;
    min-width: 38px;
    display: flex;
    align-items: center;
    justify-content: center;
    gap: 6px;
    padding: 0 10px;
    border-radius: 12px;
    cursor: pointer;
  }
  button:hover {
    background: #8996b22b;
  }
  .glass button[aria-pressed='true'],
  .glass button[aria-pressed='true']:hover {
    background: #1165de;
    color: white;
    box-shadow: 0 1px 4px #12469738;
  }
  button:focus-visible {
    outline: 2px solid #4595fa;
  }
  .filtering::after {
    content: '';
    width: 6px;
    height: 6px;
    border-radius: 50%;
    background: #3186ff;
  }
  .separator {
    height: 18px;
    width: 1px;
    background: #8895aa52;
    margin-inline: 2px;
  }
  .legend {
    margin-top: 8px;
    padding: 7px 12px;
    font-size: 11px;
    gap: 8px;
  }
  .legend div {
    width: 78px;
    height: 6px;
    border-radius: 4px;
    background: linear-gradient(90deg, #6fc6ff, #397cf4, #6e43d8, #e04293);
  }
  @container (max-width: 340px) {
    .toolbar button {
      min-width: 31px;
      padding: 0 4px;
    }
  }
  @container (max-width: 720px) {
    button span {
      display: none;
    }
    button {
      padding: 0 8px;
    }
  }
</style>
