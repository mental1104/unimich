<script lang="ts">
  import { lang } from '#lib/stores/preferences.store.ts';
  import { browsePreferences } from '#lib/utils/browse-preferences.ts';
  import { cityScale, type CityFeature, type CityMapResult } from '#lib/utils/city-map.ts';
  import type { MapMarkerResponseDto } from '@immich/sdk';
  import { Icon } from '@immich/ui';
  import { mdiChevronDown } from '@mdi/js';
  import type { Map } from 'maplibre-gl';
  import { tick, untrack } from 'svelte';
  import { t } from 'svelte-i18n';
  import { Control, FillLayer, GeoJSON, LineLayer, Marker } from 'svelte-maplibre';
  import type { SelectionBBox } from './types.ts';

  interface Props {
    map: Map;
    markers: MapMarkerResponseDto[] | undefined;
    zoom: number;
    usePhotoStyle: boolean;
    selected: string | undefined;
    onSelect: (ids: string[], bbox: SelectionBBox, name: string, code: string) => void;
  }

  let { map, markers, zoom, selected, onSelect, usePhotoStyle }: Props = $props();
  let result = $state.raw<CityMapResult>();
  let failed = $state(false);
  let retry = $state(0);
  let expanded = $state(untrack(() => map.getContainer().clientWidth >= 800));
  let hover = $state<string>();
  const number = $derived(new Intl.NumberFormat($lang));
  const compact = $derived(new Intl.NumberFormat($lang, { notation: 'compact' }));
  const thresholds = [1, 10, 20, 50, 100];
  const preferences = $derived(browsePreferences('map'));
  let minimumAssets = $derived.by(() => {
    const saved = Number(preferences.read('cityMinimum'));
    return thresholds.includes(saved) ? saved : 10;
  });
  // 选择 100+ 时，去掉已无对应城市的第一档，避免重复标注。
  const scale = $derived(cityScale.filter((_, index) => (cityScale[index + 1]?.minimum ?? Infinity) > minimumAssets));
  const allCities = $derived(result?.cities.features ?? []);
  // 只筛选城市图层，保留原始区划索引和全部标记，供点选和切换模式使用。
  const cities = $derived(allCities.filter(({ properties }) => properties.count >= minimumAssets));
  const cityData = $derived({ type: 'FeatureCollection' as const, features: cities });

  const hoveredCity = $derived(cities.find(({ properties }) => properties.code === hover));
  const cityName = ({ properties }: CityFeature) =>
    $lang.startsWith('zh') ? properties.name : properties.nameEn || properties.name;

  // 城市分布图不需要密集的公路编号，离开时恢复底图设置。
  $effect(() => {
    if (!usePhotoStyle) return;
    const layer = 'roads_shields';
    const current = map;
    let hidden = false;
    const hideShields = () => {
      if (current.getLayer(layer) && current.getLayoutProperty(layer, 'visibility') !== 'none') {
        hidden = true;
        current.setLayoutProperty(layer, 'visibility', 'none');
      }
    };
    current.on('style.load', hideShields);
    hideShields();
    return () => {
      current.off('style.load', hideShields);
      if (hidden && current.getLayer(layer)) current.setLayoutProperty(layer, 'visibility', 'visible');
    };
  });

  $effect(() => {
    void retry;
    failed = false;
    result = undefined;
    const points = markers;
    if (!points) return;

    // 只在进入城市模式、筛选变化或重试时计算，不随视口变化重复归属。
    const coordinates = untrack(() => {
      const pairs = new Float64Array(points.length * 2);
      for (const [index, marker] of points.entries()) {
        pairs[index * 2] = marker.lon;
        pairs[index * 2 + 1] = marker.lat;
      }
      return pairs;
    });
    const worker = new Worker(new URL('../../../workers/city-map.ts', import.meta.url), { type: 'module' });
    worker.addEventListener('message', ({ data }: MessageEvent<CityMapResult | null>) => {
      result = data ?? undefined;
      failed = !data;
      worker.terminate();
    });
    worker.addEventListener('error', () => {
      failed = true;
      worker.terminate();
    });
    worker.postMessage(coordinates, [coordinates.buffer]);
    return () => worker.terminate();
  });

  async function select(city: CityFeature | undefined) {
    if (!city || !result || !markers) return;
    const ids: string[] = [];
    const { membership } = result;
    const bounds = { west: 180, south: 90, east: -180, north: -90 };
    for (let i = 0; i < membership.length; i++) {
      if (membership[i] !== city.properties.index) continue;
      const { id, lon, lat } = markers[i];
      ids.push(id);
      bounds.west = Math.min(bounds.west, lon);
      bounds.east = Math.max(bounds.east, lon);
      bounds.south = Math.min(bounds.south, lat);
      bounds.north = Math.max(bounds.north, lat);
    }
    if (ids.length === 0) return;
    expanded = false;
    hover = undefined;
    onSelect(ids, bounds, cityName(city), city.properties.code);
    // 先等时间线分配空间，再用市界而非照片分布决定视野。
    await tick();
    if (city.bbox && city.bbox.length === 4) {
      map.resize();
      const { clientWidth, clientHeight } = map.getContainer();
      const padding = Math.min(62, Math.floor(Math.min(clientHeight, clientWidth) / 5));
      map.fitBounds(city.bbox, {
        maxZoom: 12,
        padding: { left: padding, right: padding, top: padding * 2, bottom: padding },
      });
    }
  }

  // 小比例尺下只给足够大的城市显示标注，避免遮住整块市域。
  const labels = $derived.by(() => {
    const pixels = (512 * 2 ** zoom) / 360;
    const placed: CityFeature[] = [];
    for (const city of cities) {
      if (!city.bbox || city.bbox.length !== 4) continue;
      const [w, s, e, n] = city.bbox;
      if ((e - w) * pixels < 85 || (n - s) * pixels < 40) continue;
      const [x, y] = city.properties.center;
      if (
        placed.some(
          ({ properties: { center } }) =>
            Math.abs(center[0] - x) * pixels < 106 && Math.abs(center[1] - y) * pixels < 48,
        )
      )
        continue;
      placed.push(city);
    }
    return placed;
  });
</script>

<Control position="top-left">
  <div class="cities" data-testid="city-summary">
    {#if failed}
      <div role="alert">
        {$t('map_city_error')} <button type="button" class="retry" onclick={() => retry++}>{$t('retry')}</button>
      </div>
    {:else if !result}
      <div role="status">{$t('loading')}…</div>
    {:else}
      <button type="button" class="total" aria-expanded={expanded} onclick={() => (expanded = !expanded)}>
        <strong>{$t('map_city_total', { values: { count: cities.length } })}</strong>
        <span class:open={expanded}><Icon icon={mdiChevronDown} size="19" /></span>
      </button>
      {#if expanded}
        <div class="scale">
          {#each scale as step (step.minimum)}
            <div>
              <i style:background={step.color}></i>{compact.format(Math.max(minimumAssets, step.minimum))}+
            </div>
          {/each}
        </div>
        <label class="minimum">
          {$t('map_city_minimum')}
          <select
            value={minimumAssets}
            onchange={(event) => {
              minimumAssets = Number(event.currentTarget.value);
              preferences.save('cityMinimum', String(minimumAssets));
              hover = undefined;
            }}
          >
            {#each thresholds as count (count)}
              <option value={count}>{count === 1 ? $t('all') : number.format(count) + '+'}</option>
            {/each}
          </select>
        </label>
        {#if cities.length}
          <div class="ranking">
            {#each cities as city (city.properties.code)}
              {const { code, count, color } = $derived(city.properties)}
              <button
                type="button"
                data-city={code}
                class:current={code === selected || code === hover}
                onclick={() => select(city)}
                onmouseenter={() => (hover = code)}
                onmouseleave={() => (hover = undefined)}
              >
                <i style:background={color}></i>
                <span>{cityName(city)}</span>
                <b>{number.format(count)}</b>
              </button>
            {/each}
          </div>
        {/if}
        <div class="source">
          {#if result.unmatched}
            <p>{$t('map_city_unmatched', { values: { count: result.unmatched } })}</p>
          {/if}
          {$t('map_city_scope')} ·
          <a href="/map-data/china-cities.LICENSE.txt" target="_blank" rel="noreferrer">CTAmap 2.0</a>
        </div>
      {/if}
    {/if}
  </div>
</Control>

{#if result && cities.length > 0}
  <GeoJSON
    id="geojson-cities"
    data={cityData}
    attribution="<a href=&quot;/map-data/china-cities.LICENSE.txt&quot; target=&quot;_blank&quot; rel=&quot;noreferrer&quot;>CTAmap 2.0</a>"
  >
    <FillLayer
      id="city-colors"
      beforeLayerType="symbol"
      hoverCursor="pointer"
      paint={{
        'fill-color': ['get', 'color'],
        'fill-opacity': ['case', ['==', ['get', 'code'], hover ?? selected ?? ''], 0.87, 0.66],
      }}
      onmousemove={({ features }) => (hover = features[0]?.properties?.code)}
      onmouseleave={() => (hover = undefined)}
      onclick={({ features }) =>
        select(cities.find(({ properties }) => properties.code === features[0]?.properties?.code))}
    />
    <LineLayer
      id="city-edges"
      beforeLayerType="symbol"
      interactive={false}
      paint={{
        'line-color': ['case', ['==', ['get', 'code'], hover ?? selected ?? ''], '#ffffff', ['get', 'color']],
        'line-width': ['case', ['==', ['get', 'code'], hover ?? selected ?? ''], 2.5, 1.2],
      }}
    />
  </GeoJSON>
  {#if hoveredCity && !labels.includes(hoveredCity)}
    <Marker
      lngLat={hoveredCity.properties.center}
      interactive={false}
      anchor="bottom"
      offset={[0, -9]}
      class="pointer-events-none"
    >
      <span class="city-label">
        <span>{cityName(hoveredCity)}</span>
        <strong>{number.format(hoveredCity.properties.count)}</strong>
      </span>
    </Marker>
  {/if}
  {#each labels as city (city.properties.code)}
    <Marker lngLat={city.properties.center} asButton onclick={() => select(city)}>
      <span class="city-label">
        <span>{cityName(city)}</span>
        <strong>{number.format(city.properties.count)}</strong>
      </span>
    </Marker>
  {/each}
{/if}

<style>
  .cities,
  .city-label {
    width: 244px;
    border-radius: 16px;
    background: var(--map-glass);
    backdrop-filter: blur(18px);
    color: var(--map-ink);
    box-shadow: var(--map-shadow);
    font:
      500 13px/1.4 system-ui,
      sans-serif;
    font-variant-numeric: tabular-nums;
  }
  .cities {
    padding: 7px 10px;
  }
  .cities button {
    cursor: pointer;
  }
  .cities .total,
  .ranking button {
    width: 100%;
    display: flex;
    align-items: center;
    padding: 6px 5px;
    gap: 9px;
    border-radius: 9px;
  }
  .total strong {
    font-size: 15px;
    margin-inline-end: auto;
  }
  .total .open {
    transform: rotate(180deg);
  }
  .scale {
    display: flex;
    gap: 2px;
    margin: 6px 2px 10px;
    font-size: 10px;
    text-align: center;
  }
  .scale div {
    flex: 1;
  }
  .scale i {
    display: block;
    height: 7px;
    border-radius: 2px;
    margin-bottom: 4px;
  }
  .minimum {
    display: flex;
    align-items: center;
    gap: 7px;
    padding: 5px;
    margin-bottom: 4px;
    cursor: pointer;
    font-size: 12px;
  }
  .minimum select {
    margin-inline-start: auto;
    border: 1px solid #8996b270;
    border-radius: 8px;
    padding: 4px 8px;
    background: transparent;
    color: inherit;
    cursor: pointer;
    font-weight: 600;
  }
  .ranking {
    max-height: min(34cqh, 245px);
    overflow-y: auto;
    overscroll-behavior: contain;
  }
  .ranking button.current,
  .ranking button:hover {
    background: #889ec72b;
  }
  .ranking i {
    width: 10px;
    height: 10px;
    border-radius: 50%;
    flex-shrink: 0;
  }
  .ranking span {
    margin-inline-end: auto;
    text-align: start;
    overflow: hidden;
    white-space: nowrap;
    text-overflow: ellipsis;
  }
  .source {
    margin-top: 6px;
    border-top: 1px solid #8996b238;
    padding: 8px 5px 2px;
    font-size: 11px;
    opacity: 0.8;
  }
  .source a,
  .retry {
    text-decoration: underline;
  }
  .city-label {
    display: flex;
    flex-direction: column;
    align-items: center;
    width: max-content;
    max-width: 110px;
    border-radius: 11px;
    padding: 4px 10px;
    cursor: pointer;
    font-size: 11px;
  }
  .city-label strong {
    font-size: 14px;
  }
  @container (max-width: 600px) {
    .cities {
      width: 220px;
    }
    .cities:has([aria-expanded='false']) {
      width: max-content;
    }
    .total strong {
      font-size: 13px;
    }
  }
  @container (max-height: 430px) {
    .cities {
      max-height: calc(100cqh - 100px);
      overflow-y: auto;
    }
  }
</style>
