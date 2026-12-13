<script lang="ts">
  import { createPreloadedQuery } from '#lib/queries/client.ts';
  import { getPublicConfigQuery } from '#lib/queries/config-public.query.ts';
  import type { GeoPoint } from '#lib/queries/geo-fill.query.ts';
  import { lang, mapSettings } from '#lib/stores/preferences.store.ts';
  import { getAssetMediaUrl } from '#lib/utils.ts';
  import { photoMapStyle } from '#lib/utils/map-style.ts';
  import { AssetMediaSize } from '@immich/sdk';
  import { Icon, Theme, themeManager } from '@immich/ui';
  import { mdiClose, mdiFitToScreenOutline, mdiMagnify } from '@mdi/js';
  import { LngLatBounds, type GeoJSONSource, type Map as LibreMap } from 'maplibre-gl';
  import { onDestroy, untrack } from 'svelte';
  import { t } from 'svelte-i18n';
  import { AttributionControl, GeoJSON, MapLibre, Marker, MarkerLayer, NavigationControl } from 'svelte-maplibre';
  import PhotoMapPin from '../PhotoMapPin.svelte';
  import { readClusterSelection } from '../cluster-selection.ts';
  import type { LocatedPhoto } from './geo-fill.ts';

  interface Props {
    photos: LocatedPhoto[];
    before: LocatedPhoto | undefined;
    after: LocatedPhoto | undefined;
    point: GeoPoint | undefined;
    editable: boolean;
    onPick: (point: GeoPoint) => void;
    onSearch: () => void;
  }
  let { photos, before, after, point, editable, onPick, onSearch }: Props = $props();
  const config = createPreloadedQuery(getPublicConfigQuery);
  const dark = $derived($mapSettings.allowDarkMode && themeManager.value === Theme.Dark);
  const style = $derived(dark ? config.data.map.darkStyle : config.data.map.lightStyle);
  const formatter = $derived(new Intl.NumberFormat($lang, { notation: 'compact' }));
  let map = $state<LibreMap>();
  let cluster = $state.raw<LocatedPhoto[]>([]);
  let error = $state(false);
  let version = 0;
  const near = $derived([before, after].filter((p): p is LocatedPhoto => !!p));
  const topPhoto = $derived(before && after && before.latitude < after.latitude ? after : before);
  const other = $derived(photos.filter((p) => p !== before && p !== after));
  const geojson = $derived({
    type: 'FeatureCollection' as const,
    features: other.map(({ id, latitude, longitude }, order) => ({
      type: 'Feature' as const,
      geometry: { type: 'Point' as const, coordinates: [longitude, latitude] },
      properties: { id, order },
    })),
  });

  $effect(() => {
    const language = $lang,
      night = dark;
    map?.setStyle(style, { transformStyle: (_, incoming) => photoMapStyle(incoming, night, language) });
  });

  function fit(points: GeoPoint[]) {
    if (!map || points.length === 0) return;
    const bounds = new LngLatBounds();
    for (const p of points) bounds.extend([p.longitude, p.latitude]);
    const size = map.getContainer();
    const padding = Math.max(0, Math.min(90, Math.floor(Math.min(size.clientHeight, size.clientWidth) / 3)));
    map.fitBounds(bounds, { padding, animate: false, maxZoom: 16 });
  }

  // 首先看前后两张。其他三天内的参考照始终在图层中，可一键缩放到全部。
  $effect(() => {
    const active = map,
      pair = near,
      all = photos;
    version++;
    cluster = [];
    if (active) untrack(() => fit(pair.length > 0 ? pair : all));
  });
  // 横竖屏切换后，原缩放级别可能把两张参考照都移出视野。
  $effect(() => {
    const active = map;
    if (!active) return;
    function reframe() {
      if (cluster.length > 0) {
        fit(cluster);
      } else if (point && near.every((p) => p.latitude !== point.latitude || p.longitude !== point.longitude)) {
        fit([point]);
      } else {
        fit(near.length > 0 ? near : photos);
      }
    }
    active.on('resize', reframe);
    return () => {
      active.off('resize', reframe);
    };
  });
  $effect(() => {
    const marker = point,
      active = map;
    if (!active || !marker) return;
    untrack(() => {
      const center: [number, number] = [marker.longitude, marker.latitude];
      if (!editable || !active.getBounds().contains(center)) active.jumpTo({ center, zoom: 16 });
    });
  });
  onDestroy(() => {
    version++;
  });

  function pick(p: GeoPoint) {
    version++;
    cluster = [];
    if (editable) onPick({ latitude: p.latitude, longitude: p.longitude });
  }

  async function choose(clusterId: number, count: number) {
    const source = map?.getSource<GeoJSONSource>('geo-fill');
    if (!source) return;
    const current = ++version;
    try {
      const result = await readClusterSelection(source, clusterId, count, () => current === version);
      if (!result || current !== version) return;
      const ids = new Set(result.ids);
      cluster = other.filter((photo) => ids.has(photo.id));
      fit(cluster);
    } catch {
      if (current === version) error = true;
    }
  }
</script>

<div class="map">
  <svelte:boundary>
    <MapLibre
      bind:map
      style=""
      class="photo-map h-full"
      maxZoom={18}
      attributionControl={false}
      onerror={(e) => {
        if (e.error?.name !== 'AbortError' && !map?.getStyle()?.layers.length) error = true;
      }}
      onload={() => (error = false)}
      onclick={(event) => {
        const { lat, lng } = event.lngLat.wrap();
        pick({ latitude: lat, longitude: lng });
      }}
    >
      <NavigationControl position="top-right" showCompass={false} />
      <AttributionControl compact />
      <GeoJSON
        data={geojson}
        id="geo-fill"
        promoteId="id"
        cluster={{ radius: 55, maxZoom: 18, properties: { order: ['min', ['get', 'order']] } }}
      >
        <MarkerLayer
          applyToClusters
          asButton
          onclick={({ feature }) => choose(feature.properties?.cluster_id, feature.properties?.point_count)}
        >
          {#snippet children({ feature })}
            <PhotoMapPin
              cover={other[feature.properties?.order]?.id}
              count={feature.properties?.point_count}
              {formatter}
            />
          {/snippet}
        </MarkerLayer>
        <MarkerLayer
          applyToClusters={false}
          asButton
          onclick={({ feature }) => {
            const target = other[feature.properties?.order];
            if (target?.id === feature.properties?.id && target) pick(target);
          }}
        >
          {#snippet children({ feature })}
            <PhotoMapPin cover={feature.properties?.id} count={1} {formatter} />
          {/snippet}
        </MarkerLayer>
      </GeoJSON>
      {#each near as photo (photo.id)}
        <Marker
          asButton
          zIndex={2}
          lngLat={[photo.longitude, photo.latitude]}
          offset={[0, photo === topPhoto ? -36 : 36]}
          onclick={() => pick(photo)}
        >
          <span class="anchor" class:later={photo === after} class:below={photo !== topPhoto}>
            <img src={getAssetMediaUrl({ id: photo.id, size: AssetMediaSize.Thumbnail })} alt="" />
            <span
              >{photo === before ? $t('geo_fill_earlier') : $t('geo_fill_later')}<br />{photo.localDateTime.slice(
                11,
                16,
              )}</span
            >
          </span>
        </Marker>
      {/each}
      {#if point}
        <Marker lngLat={[point.longitude, point.latitude]} class="chosen-point" interactive={false} zIndex={4}>
          <span class="dot"></span>
        </Marker>
      {/if}
    </MapLibre>
    {#snippet failed()}<div class="error">{$t('errors.unable_to_load_map')}</div>{/snippet}
  </svelte:boundary>
  {#if error}<div class="error" role="alert">{$t('errors.unable_to_load_map')}</div>{/if}
  {#if editable}
    <div class="tools">
      <button type="button" data-testid="geo-fill-search" aria-label={$t('search_places')} onclick={onSearch}
        ><Icon icon={mdiMagnify} size="18" /><span>{$t('search_places')}</span></button
      >
      {#if photos.length}
        <button type="button" class="fit" title={$t('map_fit_photos')} onclick={() => fit(photos)}>
          <Icon icon={mdiFitToScreenOutline} size="18" />{$t('geo_fill_refs', { values: { count: photos.length } })}
        </button>
      {/if}
    </div>
  {/if}
  {#if cluster.length}
    <div class="cluster">
      <div>
        {$t('geo_fill_pick_group', { values: { count: cluster.length } })}
        <button type="button" aria-label={$t('close')} onclick={() => (cluster = [])}
          ><Icon icon={mdiClose} size="18" /></button
        >
      </div>
      <div class="list">
        {#each cluster as photo (photo.id)}
          <button type="button" onclick={() => pick(photo)}
            ><img
              loading="lazy"
              src={getAssetMediaUrl({ id: photo.id, size: AssetMediaSize.Thumbnail })}
              alt={photo.fileName}
            />{photo.localDateTime.slice(5, 16).replace('T', ' ')}</button
          >
        {/each}
      </div>
    </div>
  {/if}
</div>

<style>
  .map {
    height: 100%;
    min-height: 0;
    position: relative;
    isolation: isolate;
    overflow: hidden;
    background: var(--gf-subtle);
  }
  .map :global(.maplibregl-canvas) {
    cursor: crosshair;
  }
  .map :global(.chosen-point) {
    pointer-events: none;
  }
  .tools,
  .cluster,
  .error {
    position: absolute;
    z-index: 5;
    background: var(--gf-bg);
    color: var(--gf-ink);
    border-radius: 14px;
    padding: 4px;
    box-shadow: 0 2px 10px #122a4a26;
  }
  .tools {
    left: 10px;
    top: 10px;
    max-width: calc(100% - 70px);
    display: flex;
    flex-wrap: wrap;
  }
  button {
    display: flex;
    align-items: center;
    gap: 5px;
    min-height: 36px;
    font-size: 13px;
    font-weight: 500;
    padding: 5px 10px;
    border-radius: 11px;
    cursor: pointer;
  }
  button:hover {
    background: var(--gf-soft);
    color: var(--gf-accent);
  }
  .cluster {
    left: 10px;
    bottom: 32px;
    max-width: calc(100% - 20px);
    padding: 0 10px 8px;
  }
  .cluster > div {
    display: flex;
    justify-content: space-between;
    align-items: center;
  }
  .list {
    overflow-x: auto;
    gap: 4px;
  }
  .list button {
    flex-direction: column;
    font-size: 11px;
    white-space: nowrap;
    padding: 5px;
  }
  .list img {
    height: 58px;
    width: 80px;
    border-radius: 7px;
    object-fit: cover;
  }
  .error {
    bottom: 32px;
    left: 10px;
    padding: 8px;
  }
  .anchor {
    display: flex;
    align-items: center;
    gap: 7px;
    font:
      600 12px/1.5 system-ui,
      sans-serif;
    background: var(--gf-bg);
    color: var(--gf-before);
    border-radius: 12px;
    box-shadow: 0 2px 10px #122a4a44;
    padding: 4px 8px 4px 4px;
    cursor: pointer;
  }
  .anchor img {
    width: 40px;
    height: 40px;
    border-radius: 9px;
    object-fit: cover;
  }
  .anchor:after {
    content: '';
    position: absolute;
    left: 50%;
    width: 10px;
    height: 10px;
    bottom: -5px;
    border-radius: 50%;
    background: currentColor;
    transform: translateX(-50%);
  }
  .anchor.later {
    color: var(--gf-accent);
  }
  .below:after {
    top: -5px;
  }
  .dot {
    display: block;
    border: 3px solid white;
    background: #1165de;
    border-radius: 50%;
    width: 18px;
    height: 18px;
    box-shadow:
      0 0 0 6px #1165de44,
      0 2px 6px #13284d44;
  }
  @media (max-width: 530px) {
    .tools button span,
    .anchor img {
      display: none;
    }
    .anchor {
      font-size: 11px;
      padding: 3px 6px;
    }
    .tools {
      top: 5px;
      left: 5px;
    }
    .tools button {
      font-size: 12px;
      padding-inline: 6px;
      min-height: 32px;
    }
    .fit {
      font-size: 11px;
    }
  }
</style>
