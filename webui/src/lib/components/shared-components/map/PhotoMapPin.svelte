<script lang="ts">
  import { getAssetMediaUrl } from '#lib/utils.ts';
  import type { PlaceLabel } from '#lib/utils/offline-places.ts';
  import { AssetMediaSize } from '@immich/sdk';
  import { t } from 'svelte-i18n';

  interface Props {
    cover?: string | undefined;
    count: number;
    formatter: Intl.NumberFormat;
    selected?: boolean;
    location?: PlaceLabel | undefined;
  }

  let { cover, count, formatter, selected = false, location }: Props = $props();
  let failed = $state<string>();
  const photo = $derived(cover && failed !== cover);
  const label = $derived(
    [location?.title, location?.subtitle, $t('assets_count', { values: { count } })].filter(Boolean).join(' · '),
  );
  const tier = $derived(count >= 10_000 ? 4 : count >= 1000 ? 3 : count >= 100 ? 2 : count >= 10 ? 1 : 0);
</script>

<span
  class="pin"
  class:photo
  class:stack={photo && count > 1}
  class:selected
  style:--tier={tier}
  title={location?.title ? undefined : label}
>
  <span class="sr-only">{label}</span>
  {#if location?.title}
    <span aria-hidden="true" class="place-label">
      <span class="block text-[13px] font-semibold">{location.title}</span>
      {#if location.subtitle}<span class="mt-0.5 block opacity-75">{location.subtitle}</span>{/if}
    </span>
  {/if}
  {#if photo && cover}
    <img
      src={getAssetMediaUrl({ id: cover, size: AssetMediaSize.Thumbnail })}
      alt=""
      draggable="false"
      loading="lazy"
      decoding="async"
      onerror={() => (failed = cover)}
    />
  {/if}
  {#if !photo || count > 1}
    <span aria-hidden="true" class:badge={photo}>{formatter.format(count)}</span>
  {/if}
</span>

<style>
  .pin {
    --diameter: calc(29px + 6px * var(--tier));
    display: grid;
    position: relative;
    isolation: isolate;
    place-items: center;
    min-width: var(--diameter);
    height: var(--diameter);
    padding: 0 5px;
    color: white;
    font:
      650 12px/1 system-ui,
      sans-serif;
    font-variant-numeric: tabular-nums;
    border: 2px solid white;
    border-radius: 99px;
    background: hsl(calc(207 + 6 * var(--tier)) 79% calc(47% - 1% * var(--tier)));
    box-shadow:
      0 2px 5px #142c533d,
      0 6px 14px #142c5321;
    transition: transform 160ms ease;
    cursor: pointer;
  }

  .photo {
    --diameter: calc(48px + 3px * var(--tier));
    width: var(--diameter);
    padding: 0;
    border: none;
    border-radius: 13px;
    background: white;
  }
  .photo img,
  .stack::before {
    width: 100%;
    height: 100%;
    position: absolute;
    inset: 0;
    border-radius: inherit;
    border: 3px solid white;
    object-fit: cover;
    background: #dae5ef;
  }
  .stack::before {
    content: '';
    transform: translate(2px, -3px) rotate(8deg);
    box-shadow: 0 1px 6px #13274a38;
  }
  .photo::after {
    content: '';
    position: absolute;
    bottom: -6px;
    left: calc(50% - 7px);
    width: 14px;
    height: 8px;
    clip-path: polygon(0 0, 100% 0, 50% 100%);
    background: white;
  }
  .place-label {
    position: absolute;
    top: calc(100% + 11px);
    width: max-content;
    max-width: min(205px, 60vw);
    border-radius: 10px;
    padding: 7px 10px;
    background: var(--map-glass);
    color: var(--map-ink);
    box-shadow: var(--map-shadow);
    font-size: 12px;
    line-height: 1.4;
    font-weight: 500;
    overflow-wrap: anywhere;
    text-align: center;
    pointer-events: none;
    visibility: hidden;
  }
  .pin:hover .place-label,
  :global(.maplibregl-marker:focus-visible) .place-label {
    visibility: visible;
  }
  .badge {
    z-index: 1;
    position: absolute;
    bottom: -3px;
    right: -10px;
    min-width: 22px;
    padding: 3px 5px;
    border: 2px solid white;
    border-radius: 99px;
    background: #145ddb;
    box-shadow: 0 1px 4px #13274a47;
    white-space: nowrap;
    font-size: 11px;
  }
  .selected,
  :global(.maplibregl-marker:focus-visible) .pin {
    outline: 3px solid #1671fa;
    outline-offset: 3px;
  }
  @media (hover: hover) and (prefers-reduced-motion: no-preference) {
    .pin:hover {
      transform: translateY(-3px) scale(1.12);
    }
  }
</style>
