<script lang="ts">
  import { offlinePlaces } from '#lib/managers/offline-places.svelte.ts';
  import { createPreloadedQuery, queryClient } from '#lib/queries/client.ts';
  import { getPublicConfigQuery } from '#lib/queries/config-public.query.ts';
  import { getGeoHeatQuery, type GeoHeatBounds, type GeoPoint } from '#lib/queries/geo-fill.query.ts';
  import { lang, mapSettings } from '#lib/stores/preferences.store.ts';
  import { getAssetMediaUrl } from '#lib/utils.ts';
  import { photoMapStyle } from '#lib/utils/map-style.ts';
  import { AssetMediaSize } from '@immich/sdk';
  import { Icon, Theme, themeManager } from '@immich/ui';
  import { mdiClose, mdiFire, mdiFitToScreenOutline, mdiMagnify } from '@mdi/js';
  import { createQuery } from '@tanstack/svelte-query';
  import { LngLatBounds, type GeoJSONSource, type Map as LibreMap } from 'maplibre-gl';
  import { onDestroy, untrack } from 'svelte';
  import { t } from 'svelte-i18n';
  import {
    AttributionControl,
    CircleLayer,
    GeoJSON,
    HeatmapLayer,
    MapLibre,
    Marker,
    MarkerLayer,
    NavigationControl,
  } from 'svelte-maplibre';
  import PhotoMapPin from '../PhotoMapPin.svelte';
  import { readClusterSelection } from '../cluster-selection.ts';
  import type { LocatedPhoto } from './geo-fill.ts';
  import { frequentPlaces, heatBounds } from './geo-heat.ts';

  interface Props {
    photos: LocatedPhoto[];
    before: LocatedPhoto | undefined;
    after: LocatedPhoto | undefined;
    point: GeoPoint | undefined;
    editable: boolean;
    holdPoint: boolean;
    refsReady: boolean;
    onPick: (point: GeoPoint) => void;
    onSearch: () => void;
  }
  let { photos, before, after, point, editable, holdPoint, refsReady, onPick, onSearch }: Props = $props();
  const config = createPreloadedQuery(getPublicConfigQuery);
  const dark = $derived($mapSettings.allowDarkMode && themeManager.value === Theme.Dark);
  const style = $derived(dark ? config.data.map.darkStyle : config.data.map.lightStyle);
  const formatter = $derived(new Intl.NumberFormat($lang, { notation: 'compact' }));
  let map = $state<LibreMap>();
  let cluster = $state.raw<LocatedPhoto[]>([]);
  let error = $state(false);
  let showHeat = $state(true);
  let viewport = $state.raw<GeoHeatBounds>();
  const heatEnabled = $derived(editable && showHeat);
  const frequent = createQuery(
    () => getGeoHeatQuery(heatEnabled),
    () => queryClient,
  );
  const places = $derived(frequentPlaces(frequent.data ?? []));
  const heat = createQuery(
    () => getGeoHeatQuery(heatEnabled && !!viewport, viewport ?? null),
    () => queryClient,
  );
  const heatPoints = $derived(viewport ? (heat.data ?? []) : []);
  const heatData = $derived({
    type: 'FeatureCollection' as const,
    features: heatPoints.map(({ id, latitude, longitude, count }) => ({
      type: 'Feature' as const,
      geometry: { type: 'Point' as const, coordinates: [longitude, latitude] },
      properties: { id, count },
    })),
  });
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
    map?.setStyle(style, {
      transformStyle: (previous, incoming) => {
        const next = photoMapStyle(incoming, night, language);
        if (!previous) return next;
        // 与主地图一致，切换主题时保留自定义图层，并放在地名之下。
        for (const [id, source] of Object.entries(previous.sources)) {
          if (id === 'geo-fill' || id === 'geo-fill-heat') next.sources[id] = source;
        }
        const layers = previous.layers.filter(
          (layer) => 'source' in layer && (layer.source === 'geo-fill' || layer.source === 'geo-fill-heat'),
        );
        const symbol = next.layers.findIndex((layer) => layer.type === 'symbol');
        next.layers.splice(symbol === -1 ? next.layers.length : symbol, 0, ...layers);
        return next;
      },
    });
  });

  $effect(() => {
    const active = map;
    if (!active || !heatEnabled) return;
    let timer: ReturnType<typeof setTimeout>;
    function update() {
      clearTimeout(timer);
      timer = setTimeout(() => {
        const bounds = active?.getBounds();
        if (bounds)
          viewport = heatBounds({
            west: bounds.getWest(),
            east: bounds.getEast(),
            north: bounds.getNorth(),
            south: bounds.getSouth(),
          });
      }, 140);
    }
    update();
    active.on('moveend', update);
    return () => {
      clearTimeout(timer);
      active.off('moveend', update);
      viewport = undefined;
    };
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
    if (active && !untrack(() => holdPoint && !!point)) untrack(() => fit(pair.length > 0 ? pair : all));
  });
  // 没有时间参考时先展示常拍地周边，不自动为照片选点。
  $effect(() => {
    if (!map || !heatEnabled || !refsReady || photos.length > 0 || places.length === 0 || untrack(() => !!point))
      return;
    const { longitude, latitude } = places[0];
    untrack(() => map?.jumpTo({ center: [longitude, latitude], zoom: 15 }));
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
        // 只有点击实际绘制的圆点才使用样本位置，其余区域仍可精确手动选点。
        if (heatEnabled && map?.getLayer('geo-fill-samples')) {
          const [hit] = map.queryRenderedFeatures(event.point, { layers: ['geo-fill-samples'] });
          const sample = hit && heatPoints.find((p) => p.id === hit.properties.id);
          if (sample) return pick(sample);
        }
        const { lat, lng } = event.lngLat.wrap();
        pick({ latitude: lat, longitude: lng });
      }}
    >
      <NavigationControl position="top-right" showCompass={false} />
      <AttributionControl
        compact
        customAttribution={`<a href="/map-data/places.LICENSE.txt" target="_blank" rel="noreferrer">${$t('geo_place_data')}</a>`}
      />
      {#if heatEnabled}
        <GeoJSON data={heatData} id="geo-fill-heat">
          <HeatmapLayer
            id="geo-fill-density"
            interactive={false}
            beforeLayerType="symbol"
            paint={{
              'heatmap-radius': ['interpolate', ['linear'], ['zoom'], 0, 19, 12, 36, 18, 51],
              'heatmap-weight': ['+', 0.25, ['*', 1.12, ['log10', ['get', 'count']]]],
              'heatmap-color': [
                'interpolate',
                ['linear'],
                ['heatmap-density'],
                0,
                'rgba(111,198,255,0)',
                0.12,
                '#6fc6ff',
                0.43,
                '#397cf4',
                0.78,
                '#6e43d8',
                1,
                '#e04293',
              ],
              'heatmap-opacity': 0.78,
            }}
          />
          <CircleLayer
            id="geo-fill-samples"
            minzoom={15}
            interactive={false}
            paint={{
              'circle-radius': ['interpolate', ['linear'], ['log10', ['get', 'count']], 0, 2.7, 3, 6.5],
              'circle-color': '#293f8e',
              'circle-stroke-color': '#fff',
              'circle-stroke-width': 1.5,
            }}
          />
        </GeoJSON>
      {/if}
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
        <button
          type="button"
          class="fit"
          title={$t('map_fit_photos')}
          aria-label={$t('geo_fill_refs', { values: { count: photos.length } })}
          onclick={() => fit(photos)}
        >
          <Icon icon={mdiFitToScreenOutline} size="18" /><span class="wide"
            >{$t('geo_fill_refs', { values: { count: photos.length } })}</span
          ><span class="narrow">{formatter.format(photos.length)}</span>
        </button>
      {/if}
      <button
        type="button"
        data-testid="geo-fill-heat"
        aria-pressed={showHeat}
        title={$t('geo_fill_heat_hint')}
        onclick={() => (showHeat = !showHeat)}
      >
        <Icon icon={mdiFire} size="18" />{$t('geo_fill_heat')}
      </button>
    </div>
  {/if}
  {#if heatEnabled && cluster.length === 0 && !error}
    {#if heatPoints.length}
      <div class="density">
        {$t('geo_fill_all_dates')}
        <span>{$t('map_density_low')}</span><i></i><span>{$t('map_density_high')}</span>
      </div>
    {/if}
    {#if places.length}
      <div class="places">
        <strong>{$t('geo_fill_hotspots')}</strong>
        {#each places as place (place.id)}
          {const label = $derived(offlinePlaces.describe(place, true).title)}
          {const name = $derived(
            [label, $t('geo_fill_use_hotspot', { values: { count: place.count } })].filter(Boolean).join(' · '),
          )}
          <button
            type="button"
            data-testid="geo-fill-hotspot"
            title={name}
            aria-label={name}
            aria-pressed={point?.latitude === place.latitude && point.longitude === place.longitude}
            onclick={() => {
              map?.jumpTo({ center: [place.longitude, place.latitude], zoom: 17 });
              pick(place);
            }}
          >
            <img src={getAssetMediaUrl({ id: place.id, size: AssetMediaSize.Thumbnail })} alt="" />
            {#if label}<span class="max-w-36 truncate">{label}</span>{/if}
            {formatter.format(place.count)}
          </button>
        {/each}
      </div>
    {/if}
    {#if frequent.isError || heat.isError || heat.isFetching || (viewport && heatPoints.length === 0)}
      <div class="heat-status" role="status" data-testid="geo-fill-heat-status">
        {#if frequent.isError || heat.isError}
          {$t('geo_fill_heat_error')}
          <button
            type="button"
            onclick={() => {
              if (frequent.isError) void frequent.refetch();
              if (heat.isError && viewport) void heat.refetch();
            }}>{$t('retry')}</button
          >
        {:else if heat.isFetching}
          {$t('loading')}…
        {:else}
          {$t('geo_fill_no_heat')}
        {/if}
      </div>
    {/if}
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
  .density,
  .tools,
  .places,
  .heat-status,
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
    white-space: nowrap;
  }
  .narrow {
    display: none;
  }
  .density {
    display: flex;
    gap: 5px;
    align-items: center;
    right: 12px;
    bottom: 33px;
    padding: 7px 11px;
    border-radius: 10px;
    font-size: 12px;
    pointer-events: none;
  }
  .density span {
    color: var(--gf-muted);
  }
  .density span:first-child {
    margin-inline-start: 5px;
  }
  .density i {
    width: 66px;
    height: 7px;
    border-radius: 6px;
    background: linear-gradient(90deg, #6fc6ff, #397cf4, #6e43d8, #e04293);
  }
  @container (max-width: 1050px) {
    .density {
      display: none;
    }
  }
  .places,
  .heat-status {
    display: flex;
    align-items: center;
    bottom: 32px;
    left: 10px;
    gap: 4px;
    max-width: calc(100% - 20px);
    font-size: 13px;
    white-space: nowrap;
    overflow-x: auto;
    scrollbar-width: thin;
  }
  @container (width > 1050px) {
    .places {
      max-width: calc(100% - 245px);
    }
  }
  .heat-status {
    top: 60px;
    bottom: auto;
    padding: 6px 10px;
    font-size: 12px;
    color: var(--gf-muted);
  }
  .heat-status button {
    min-height: 22px;
    padding-block: 0;
    color: var(--gf-accent);
  }
  .places strong {
    font-weight: 550;
    padding-inline: 8px;
  }
  .places button {
    padding: 4px 8px 4px 4px;
    font-variant-numeric: tabular-nums;
    background: var(--gf-subtle);
  }
  .places img {
    width: 38px;
    height: 38px;
    border-radius: 8px;
    object-fit: cover;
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
  button:hover,
  button[aria-pressed='true'] {
    background: var(--gf-soft);
    color: var(--gf-accent);
  }
  button[aria-pressed='true'] {
    box-shadow: inset 0 0 0 1px var(--gf-accent);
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
  @media (max-width: 620px), (min-width: 816px) and (max-width: 1140px) {
    .tools button span:not(.narrow),
    .anchor img {
      display: none;
    }
    .narrow {
      display: inline;
    }
    .places {
      left: 5px;
      bottom: 5px;
      max-width: calc(100% - 46px);
      padding: 3px;
      gap: 3px;
      font-size: 11px;
    }
    .places img {
      width: 28px;
      height: 28px;
    }
    .places strong {
      padding-inline: 4px;
    }
    .places button {
      min-height: 32px;
      font-size: 11px;
      padding: 3px 5px 3px 3px;
    }
    .heat-status {
      top: 50px;
      left: 5px;
      padding: 4px 6px;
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
