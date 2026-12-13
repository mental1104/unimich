<script lang="ts" module>
  import workerUrl from 'maplibre-gl/dist/maplibre-gl-worker.mjs?worker&url';
  import { Protocol } from 'pmtiles';

  let protocol = new Protocol();
  setWorkerUrl(workerUrl);
  void addProtocol('pmtiles', protocol.tile);
</script>

<script lang="ts">
  import OnEvents from '#lib/components/OnEvents.svelte';
  import { assetViewerManager } from '#lib/managers/asset-viewer-manager.svelte.ts';
  import { localizedLocationManager } from '#lib/managers/localized-location-manager.svelte.ts';
  import MapSettingsModal from '#lib/modals/MapSettingsModal.svelte';
  import { createPreloadedQuery } from '#lib/queries/client.ts';
  import { getPublicConfigQuery } from '#lib/queries/config-public.query.ts';
  import { lang, mapSettings } from '#lib/stores/preferences.store.ts';
  import { getAssetMediaUrl, handlePromiseError } from '#lib/utils.ts';
  import type { LocationFormatter } from '#lib/utils/localized-location.ts';
  import { photoMapStyle } from '#lib/utils/map-style.ts';
  import { leavesPhotoFilter, onPhotoChanges } from '#lib/utils/photo-refresh.svelte.ts';
  import { getMapMarkers, type MapMarkerResponseDto } from '@immich/sdk';
  import { Alert, Container, Icon, Text, Theme, modalManager, themeManager } from '@immich/ui';
  import { mdiCog, mdiMap, mdiMapMarker } from '@mdi/js';
  import type { Feature, GeoJsonProperties, Geometry, Point } from 'geojson';
  import { isEqual, omit } from 'lodash-es';
  import { DateTime, Duration } from 'luxon';
  import {
    GlobeControl,
    LngLat,
    LngLatBounds,
    Marker,
    addProtocol,
    setWorkerUrl,
    type GeoJSONSource,
    type LngLatLike,
    type Map,
    type MapMouseEvent,
  } from 'maplibre-gl';
  import { onDestroy, onMount, tick, untrack } from 'svelte';
  import { t } from 'svelte-i18n';
  import {
    AttributionControl,
    Control,
    ControlButton,
    ControlGroup,
    GeoJSON,
    GeolocateControl,
    HeatmapLayer,
    MapLibre,
    MarkerLayer,
    NavigationControl,
    Popup,
    ScaleControl,
  } from 'svelte-maplibre';
  import { afterNavigate } from '$app/navigation';
  import CityMapLayer from './CityMapLayer.svelte';
  import PhotoMapControls from './PhotoMapControls.svelte';
  import PhotoMapPin from './PhotoMapPin.svelte';
  import { readClusterSelection } from './cluster-selection.ts';
  import type { SelectionBBox } from './types.ts';

  const query = createPreloadedQuery(getPublicConfigQuery);
  const publicConfig = $derived(query.data);

  interface Props {
    ratings?: string;
    mapMarkers?: MapMarkerResponseDto[];
    showSettings?: boolean;
    zoom?: number | undefined;
    center?: LngLatLike | undefined;
    hash?: boolean;
    simplified?: boolean;
    clickable?: boolean;
    useLocationPin?: boolean;
    onOpenInMapView?: (() => Promise<void> | void) | undefined;
    onSelect?: (assetIds: string[]) => void;
    onClusterSelect?: (assetIds: string[], bbox: SelectionBBox, city?: string) => void;
    onViewportClose?: () => void;
    onGeoFill?: () => void;
    viewportGridActive?: boolean;
    autoOpenPanel?: boolean;
    onClickPoint?: ({ lat, lng }: { lat: number; lng: number }) => void;
    popup?: import('svelte').Snippet<[{ marker: MapMarkerResponseDto }]>;
    rounded?: boolean;
    showSimpleControls?: boolean;
    autoFitBounds?: boolean;
  }

  let {
    ratings,
    mapMarkers = $bindable(),
    showSettings = true,
    zoom = undefined,
    center = $bindable(undefined),
    hash = false,
    simplified = false,
    clickable = false,
    useLocationPin = false,
    onOpenInMapView = undefined,
    onSelect = () => {},
    onClusterSelect,
    onViewportClose,
    onGeoFill,
    viewportGridActive = false,
    autoOpenPanel = false,
    onClickPoint = () => {},
    popup,
    rounded = false,
    showSimpleControls = true,
    autoFitBounds = true,
  }: Props = $props();

  // Calculate initial bounds from markers once during initialization
  const initialBounds = (() => {
    if (!autoFitBounds || center || zoom !== undefined || !mapMarkers || mapMarkers.length === 0) {
      return undefined;
    }

    const bounds = new LngLatBounds();
    for (const marker of mapMarkers) {
      bounds.extend([marker.lon, marker.lat]);
    }
    return bounds;
  })();

  let map: Map | undefined = $state();
  // 面板可见不代表跟随视口；点选地点必须保留该聚合点的精确资产集合。
  let viewportSelectionActive = $state(false);
  let selectionVersion = 0;
  let marker: Marker | null = null;
  let abortController: AbortController;

  const mapTheme = $derived($mapSettings.allowDarkMode ? themeManager.value : Theme.Light);
  const styleUrl = $derived(mapTheme === Theme.Dark ? publicConfig.map.darkStyle : publicConfig.map.lightStyle);

  const explorer = $derived(!!onClusterSelect);
  const usePhotoStyle = $derived(
    explorer &&
      styleUrl === 'https://tiles.immich.cloud/v1/style/' + (mapTheme === Theme.Dark ? 'dark' : 'light') + '.json',
  );
  let mode = $state<'photos' | 'counts' | 'heat' | 'city'>('photos');
  let mapZoom = $state(0);
  let selectedCluster = $state<number>();
  let selectedCity = $state<string>();
  const markerMinZoom = $derived(mode === 'city' ? 24 : mode === 'heat' ? 13 : 0);

  function selectCity(ids: string[], bbox: SelectionBBox, name: string, code: string) {
    selectionVersion++;
    viewportSelectionActive = false;
    selectedCluster = undefined;
    selectedCity = code;
    onClusterSelect?.(ids, bbox, name);
  }

  const showHeat = $derived(mode === 'heat');
  const showCovers = $derived(mode !== 'counts' && mapZoom >= 3);
  const filtering = $derived(
    !!(
      $mapSettings.onlyFavorites ||
      $mapSettings.relativeDate ||
      $mapSettings.dateAfter ||
      $mapSettings.dateBefore ||
      $mapSettings.includeArchived ||
      $mapSettings.withPartners ||
      $mapSettings.withSharedAlbums
    ),
  );
  const formatter = $derived(new Intl.NumberFormat($lang, { notation: 'compact', maximumFractionDigits: 1 }));

  function fitPhotos(animate = true) {
    if (!map || !mapMarkers?.length) return;
    const bounds = new LngLatBounds();
    for (const { lon, lat } of mapMarkers) bounds.extend([lon, lat]);
    const padding = Math.min(
      88,
      Math.floor(Math.min(map.getContainer().clientWidth, map.getContainer().clientHeight) / 4),
    );
    const top = Math.min(152, Math.floor(map.getContainer().clientHeight / 3));
    map.fitBounds(bounds, { padding: { top, left: padding, right: padding, bottom: padding }, maxZoom: 15, animate });
  }

  export function addClipMapMarker(lng: number, lat: number) {
    if (!map) {
      return;
    }

    if (marker) {
      marker.remove();
    }

    center = { lng, lat };
    marker = new Marker().setLngLat([lng, lat]).addTo(map);
  }

  function handleAssetClick(assetId: string, map: Map | null) {
    if (!map) {
      return;
    }
    selectionVersion++;
    onSelect([assetId]);
  }

  /** 分页读取期间若用户切换选区或筛选条件，不再提交旧的地点选择。 */
  async function handleClusterClick(clusterId: number, pointCount: number, map: Map | null) {
    const source = map?.getSource<GeoJSONSource>('geojson');
    if (!source) {
      return;
    }

    viewportSelectionActive = false;
    const version = ++selectionVersion;
    const markers = mapMarkers;
    const isCurrent = () => selectionVersion === version && markers === mapMarkers;
    const selection = await readClusterSelection(source, clusterId, pointCount, isCurrent);
    if (!selection || !isCurrent()) {
      return;
    }

    const { ids, bbox } = selection;
    if (onClusterSelect && ids.length > 1) {
      selectedCity = undefined;
      selectedCluster = clusterId;
      onClusterSelect(ids, bbox);
      return;
    }

    onSelect(ids);
  }

  function handleMapClick(event: MapMouseEvent) {
    if (!clickable) {
      return;
    }

    const { lng, lat } = event.lngLat;
    onClickPoint({ lng, lat });

    if (marker) {
      marker.remove();
    }

    if (map) {
      marker = new Marker().setLngLat([lng, lat]).addTo(map);
    }
  }

  type FeaturePoint = Feature<
    Point,
    { order?: number; id: string; city: string | null; state: string | null; country: string | null }
  >;

  const asFeature = (marker: MapMarkerResponseDto, format: LocationFormatter, order: number): FeaturePoint => {
    return {
      type: 'Feature',
      id: marker.id,
      geometry: { type: 'Point', coordinates: [marker.lon, marker.lat] },
      properties: {
        id: marker.id,
        ...(explorer && { order }),
        city: marker.city ? format('city', marker.city, marker) : null,
        state: marker.state ? format('state', marker.state, marker) : null,
        country: marker.country ? format('country', marker.country) : null,
      },
    };
  };

  const geojson = $derived.by(() => {
    const format = localizedLocationManager.formatter();
    return {
      type: 'FeatureCollection' as const,
      features: mapMarkers?.map((marker, index) => asFeature(marker, format, index)) ?? [],
    };
  });

  // 用较小的半径合并邻近坐标，对数量做对数压缩，避免高频地点铺满相同的颜色。
  const densityData = $derived.by(() => ({
    type: 'FeatureCollection' as const,
    features: geojson.features.map(({ geometry }) => ({ type: 'Feature' as const, geometry, properties: {} })),
  }));

  const asMarker = (feature: Feature<Geometry, GeoJsonProperties>): MapMarkerResponseDto => {
    const featurePoint = feature as FeaturePoint;
    const coords = LngLat.convert(featurePoint.geometry.coordinates as [number, number]);
    return {
      lat: coords.lat,
      lon: coords.lng,
      id: featurePoint.properties.id,
      city: featurePoint.properties.city,
      state: featurePoint.properties.state,
      country: featurePoint.properties.country,
    };
  };

  function getFileCreatedDates() {
    const { relativeDate, dateAfter, dateBefore } = $mapSettings;

    if (relativeDate) {
      const duration = Duration.fromISO(relativeDate);
      return {
        fileCreatedAfter: duration.isValid ? DateTime.now().minus(duration).toUTC().toISO() : undefined,
      };
    }

    return {
      // $mapSettings stores no value as an empty string
      fileCreatedAfter: dateAfter || undefined,
      fileCreatedBefore: dateBefore || undefined,
    };
  }

  async function loadMapMarkers() {
    if (abortController) {
      abortController.abort();
    }
    abortController = new AbortController();

    const { includeArchived, onlyFavorites, withPartners, withSharedAlbums } = $mapSettings;
    const { fileCreatedAfter, fileCreatedBefore } = getFileCreatedDates();

    return await getMapMarkers(
      {
        ratings,
        isArchived: includeArchived || undefined,
        isFavorite: onlyFavorites || undefined,
        fileCreatedAfter,
        fileCreatedBefore,
        withPartners: withPartners || undefined,
        withSharedAlbums: withSharedAlbums || undefined,
      },
      {
        signal: abortController.signal,
      },
    );
  }

  onPhotoChanges(async (changes) => {
    if (!leavesPhotoFilter(changes, ratings, $mapSettings.onlyFavorites || undefined)) return;
    selectionVersion++;
    mapMarkers = await loadMapMarkers();
    if (viewportSelectionActive) handleViewportSelect();
    else if (viewportGridActive) onViewportClose?.();
  });

  const handleSettingsClick = async () => {
    const settings = await modalManager.show(MapSettingsModal);
    if (settings) {
      const shouldUpdate = !isEqual(omit(settings, 'allowDarkMode'), omit($mapSettings, 'allowDarkMode'));
      $mapSettings = settings;

      if (shouldUpdate) {
        selectionVersion++;
        mapMarkers = await loadMapMarkers();
        if (viewportSelectionActive) handleViewportSelect();
        else if (viewportGridActive) onViewportClose?.();
      }
    }
  };

  afterNavigate(({ shallow, type }) => {
    if (shallow && type === 'goto') return;

    if (!map) {
      return;
    }

    map.resize();

    if (location.hash) {
      const hashChangeEvent = new HashChangeEvent('hashchange');
      // eslint-disable-next-line unicorn/no-unnecessary-global-this
      globalThis.dispatchEvent(hashChangeEvent);
    }
  });

  onMount(async () => {
    if (!mapMarkers) {
      const fitOnLoad = explorer && autoFitBounds && !location.hash && !center && zoom === undefined;
      mapMarkers = await loadMapMarkers();
      if (fitOnLoad && !location.hash) fitPhotos(false);
    }
    if (autoOpenPanel) {
      // Wait for the map to finish rendering before opening the panel
      await tick();
      if (map) {
        map.resize();
        await map.once('idle');
        handleViewportSelect();
      }
    }
  });

  onDestroy(() => {
    selectionVersion++;
    abortController?.abort();
  });

  $effect(() => {
    const language = $lang;
    const dark = mapTheme === Theme.Dark;
    const adjustStyle = usePhotoStyle;
    map?.setStyle(styleUrl, {
      transformStyle: (previousStyle, incomingStyle) => {
        const nextStyle = adjustStyle ? photoMapStyle(incomingStyle, dark, language) : incomingStyle;
        if (previousStyle) {
          // Preserves the custom map markers from the previous style when the theme is switched
          // Required until https://github.com/dimfeld/svelte-maplibre/issues/146 is fixed
          const customLayers = previousStyle.layers.filter(
            (l) =>
              (l.type === 'fill' && l.source === 'geojson') ||
              (l.type === 'heatmap' && l.source === 'geojson-heat') ||
              ('source' in l && l.source === 'geojson-cities'),
          );
          const layers = [...nextStyle.layers];
          const symbol = layers.findIndex((layer) => layer.type === 'symbol');
          layers.splice(symbol === -1 ? layers.length : symbol, 0, ...customLayers);
          const sources = nextStyle.sources;

          for (const [key, value] of Object.entries(previousStyle.sources || {})) {
            if (key.startsWith('geojson')) {
              sources[key] = value;
            }
          }

          return {
            ...nextStyle,
            sources,
            layers,
          };
        }
        return nextStyle;
      },
    });
  });

  $effect(() => {
    if (!center || !zoom) {
      return;
    }

    untrack(() => map?.jumpTo({ center, zoom }));
  });

  /** 显式查看地图区域或自动打开区域面板时启用视口跟随；地点点选不调用此入口。 */
  const handleViewportSelect = () => {
    if (!map || !onClusterSelect || !mapMarkers) {
      return;
    }
    selectionVersion++;
    selectedCluster = undefined;
    selectedCity = undefined;
    viewportSelectionActive = true;
    const bounds = map.getBounds();
    const west = bounds.getWest();
    const east = bounds.getEast();

    // When zoomed out enough to see the whole world, show all markers
    const showAll = east - west >= 360;
    const visibleIds = showAll
      ? mapMarkers.map(({ id }) => id)
      : mapMarkers.filter(({ lon, lat }) => bounds.contains([lon, lat])).map(({ id }) => id);

    const bbox: SelectionBBox = {
      west: showAll ? -180 : west,
      south: showAll ? -90 : bounds.getSouth(),
      east: showAll ? 180 : east,
      north: showAll ? 90 : bounds.getNorth(),
    };
    onClusterSelect(visibleIds, bbox);
  };

  /** 仅区域浏览随视口更新；聚合点选择不因面板展开、地图resize或平移而被覆盖。 */
  const handleMoveEnd = () => {
    if (viewportGridActive && viewportSelectionActive && !assetViewerManager.isViewing) {
      handleViewportSelect();
    }
  };

  $effect(() => {
    if (!viewportGridActive) {
      selectionVersion++;
      selectedCluster = undefined;
      selectedCity = undefined;
      viewportSelectionActive = false;
    }
  });

  const onAssetsChanged = async () => {
    mapMarkers = await loadMapMarkers();
  };
</script>

<OnEvents onAssetsDelete={onAssetsChanged} onAssetsArchive={onAssetsChanged} onAssetsUnarchive={onAssetsChanged} />
<svelte:boundary>
  <!--  We handle style loading ourselves so we set style blank here -->
  <MapLibre
    {hash}
    style=""
    class="h-full {explorer ? 'photo-map' : ''} {rounded ? 'rounded-2xl' : 'rounded-none'}"
    {zoom}
    {center}
    bounds={initialBounds}
    fitBoundsOptions={{ padding: 50, maxZoom: 15 }}
    attributionControl={false}
    diffStyleUpdates={true}
    onzoom={(event) => (mapZoom = event.target.getZoom())}
    onload={(event: Map) => {
      mapZoom = event.getZoom();
      event.setMaxZoom(18);
      event.on('click', handleMapClick);
      event.on('moveend', handleMoveEnd);
      if (!simplified) {
        event.addControl(new GlobeControl(), explorer ? 'top-right' : 'top-left');
      }
    }}
    bind:map
  >
    {#snippet children({ map }: { map: Map })}
      {#if showSimpleControls}
        <NavigationControl position={explorer ? 'top-right' : 'top-left'} showCompass={!simplified} />

        {#if !simplified}
          <GeolocateControl position={explorer ? 'top-right' : 'top-left'} />
          <ScaleControl />
          <AttributionControl compact={explorer} />
          {#if explorer}
            <PhotoMapControls
              bind:mode
              {onGeoFill}
              {filtering}
              showLegend={showHeat}
              active={viewportGridActive}
              onFit={() => fitPhotos()}
              onArea={() => (viewportGridActive ? onViewportClose?.() : handleViewportSelect())}
              onSettings={handleSettingsClick}
            />
          {/if}
        {/if}
      {/if}

      {#if showSettings && !explorer}
        <Control>
          <ControlGroup>
            <ControlButton onclick={handleSettingsClick}>
              <Icon icon={mdiCog} size="70%" class="text-black/80" />
            </ControlButton>
          </ControlGroup>
        </Control>
      {/if}

      {#if onOpenInMapView && showSimpleControls}
        <Control position="top-right">
          <ControlGroup>
            <ControlButton onclick={() => onOpenInMapView()}>
              <Icon title={$t('open_in_map_view')} icon={mdiMap} size="100%" class="text-black/80" />
            </ControlButton>
          </ControlGroup>
        </Control>
      {/if}

      {#if mode === 'city'}
        <CityMapLayer
          {map}
          {usePhotoStyle}
          markers={mapMarkers}
          selected={selectedCity}
          onSelect={selectCity}
          zoom={mapZoom}
        />
      {/if}
      {#if showHeat}
        <GeoJSON data={densityData} id="geojson-heat" cluster={{ radius: 14, maxZoom: 18 }}>
          <HeatmapLayer
            id="photo-density"
            interactive={false}
            beforeLayerType="symbol"
            paint={{
              'heatmap-radius': ['interpolate', ['linear'], ['zoom'], 0, 28, 5, 55, 12, 66],
              'heatmap-weight': ['+', 0.25, ['*', 0.51, ['log10', ['coalesce', ['get', 'point_count'], 1]]]],
              'heatmap-color': [
                'interpolate',
                ['linear'],
                ['heatmap-density'],
                0,
                'rgba(111,198,255,0)',
                0.115,
                '#6fc6ff',
                0.43,
                '#397cf4',
                0.78,
                '#6e43d8',
                1,
                '#e04293',
              ],
              'heatmap-opacity': 0.85,
            }}
          />
        </GeoJSON>
      {/if}
      <!-- 地图接口按拍摄时间倒序，聚合最小下标即可取得最新封面，不逐点请求成员。 -->
      <GeoJSON
        data={geojson}
        id="geojson"
        promoteId={explorer ? 'id' : undefined}
        cluster={explorer
          ? { radius: 65, maxZoom: 18, properties: { order: ['min', ['get', 'order']] } }
          : { radius: 35, maxZoom: 18 }}
      >
        <MarkerLayer
          applyToClusters
          offset={explorer && showCovers ? [0, -53] : [0, 0]}
          minzoom={markerMinZoom}
          asButton
          onclick={({ feature }) =>
            handlePromiseError(
              handleClusterClick(feature.properties?.cluster_id, feature.properties?.point_count, map),
            )}
        >
          {#snippet children({ feature })}
            {#if explorer}
              <PhotoMapPin
                count={feature.properties?.point_count}
                cover={showCovers ? mapMarkers?.[feature.properties?.order]?.id : undefined}
                selected={selectedCluster === feature.properties?.cluster_id}
                {formatter}
              />
            {:else}
              <div
                class="flex size-10 items-center justify-center rounded-full bg-immich-primary font-mono font-bold text-white opacity-90 shadow-lg transition-all duration-200 hover:bg-immich-dark-primary hover:text-immich-dark-bg"
              >
                {feature.properties?.point_count?.toLocaleString()}
              </div>
            {/if}
          {/snippet}
        </MarkerLayer>
        <MarkerLayer
          applyToClusters={false}
          offset={explorer && showCovers ? [0, -53] : [0, 0]}
          minzoom={markerMinZoom}
          asButton
          onclick={(event) => {
            if (!popup) {
              handleAssetClick(event.feature.properties?.id, map);
            }
          }}
        >
          {#snippet children({ feature }: { feature: Feature })}
            {#if explorer}
              <PhotoMapPin
                count={1}
                location={feature.properties?.city ?? feature.properties?.state ?? feature.properties?.country}
                cover={showCovers ? feature.properties?.id : undefined}
                {formatter}
              />
            {:else if useLocationPin}
              <Icon icon={mdiMapMarker} size="50px" class="translate-y-[calc(5px-50%)] text-primary" />
            {:else}
              <img
                src={getAssetMediaUrl({ id: feature.properties?.id })}
                class="size-15 rounded-full border-2 border-immich-primary bg-immich-primary object-cover shadow-lg transition-all duration-200 hover:scale-150 hover:border-immich-dark-primary"
                alt={feature.properties?.city && feature.properties.country
                  ? $t('map_marker_for_image', {
                      values: { city: feature.properties.city, country: feature.properties.country },
                    })
                  : $t('map_marker_with_image')}
              />
            {/if}
            {#if popup}
              <Popup offset={[0, -30]} openOn="click" closeOnClickOutside>
                {@render popup({ marker: asMarker(feature) })}
              </Popup>
            {/if}
          {/snippet}
        </MarkerLayer>
      </GeoJSON>
    {/snippet}
  </MapLibre>

  {#snippet failed()}
    <Container size="small" class="p-2">
      <Alert color="warning" title={$t('errors.unable_to_load_map')} size={simplified ? 'medium' : 'large'}>
        <Text size={simplified ? 'small' : 'medium'}>{$t('errors.unable_to_load_map_description')}</Text>
      </Alert>
    </Container>
  {/snippet}
</svelte:boundary>

<style>
  :global(.photo-map) {
    container-type: size;
    --map-ink: #202c40;
    --map-glass: rgb(255 255 255 / 92%);
    --map-shadow: 0 1px 4px #15294621, 0 6px 18px #1529461a;
    background: #b8dcf7;
  }
  :global(.dark .photo-map) {
    --map-ink: #f3f7ff;
    --map-glass: rgb(38 44 55 / 94%);
    background: #112840;
  }
  :global(.photo-map .maplibregl-ctrl-group) {
    overflow: hidden;
    border-radius: 14px;
    background: var(--map-glass);
    backdrop-filter: blur(18px);
    box-shadow: var(--map-shadow);
  }
  :global(.photo-map .maplibregl-ctrl-group button) {
    width: 38px;
    height: 38px;
    border-color: #8192ad26;
  }
  :global(.dark .photo-map .maplibregl-ctrl-icon) {
    filter: invert(1);
  }
  :global(.photo-map .maplibregl-marker:is(:hover, :focus-visible)) {
    z-index: 2;
  }
  @container (max-height: 330px) {
    :global(.photo-map .maplibregl-ctrl-group button) {
      width: 30px;
      height: 30px;
    }
    :global(.photo-map .maplibregl-ctrl-top-right) {
      display: flex;
      flex-direction: row-reverse;
    }
  }
</style>
