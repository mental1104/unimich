import type { StyleSpecification } from 'maplibre-gl';
import { photoMapStyle } from './map-style';

const style: StyleSpecification = {
  version: 8,
  name: 'Immich Map',
  sources: {
    vector: { type: 'vector', url: 'https://tiles.immich.cloud/v1.json', attribution: '© OpenStreetMap' },
    geojson: { type: 'geojson', data: { type: 'FeatureCollection', features: [] } },
  },
  layers: [
    { id: 'water', source: 'vector', 'source-layer': 'water', type: 'fill', paint: { 'fill-opacity': 0.8 } },
    { id: 'roads_major', source: 'vector', 'source-layer': 'roads', type: 'line', paint: { 'line-width': 2 } },
    {
      id: 'places_locality',
      source: 'vector',
      'source-layer': 'places',
      type: 'symbol',
      layout: { 'text-field': ['get', 'name:en'] },
    },
    { id: 'address_label', source: 'vector', type: 'symbol', layout: { 'text-field': ['get', 'addr_housenumber'] } },
    { id: 'photos', source: 'geojson', type: 'heatmap' },
    {
      id: 'roads_shields',
      source: 'vector',
      'source-layer': 'roads',
      type: 'symbol',
      layout: { 'text-field': ['get', 'shield_text'] },
    },
  ],
};

describe('photoMapStyle', () => {
  it('keeps geometry, attribution, overlays and the original style when switching themes', () => {
    const original = structuredClone(style);
    const light = photoMapStyle(style, false, 'en');
    const dark = photoMapStyle(style, true, 'en');
    expect(style).toEqual(original);
    expect(light.sources).toBe(style.sources);
    expect(light.layers[0].paint).toMatchObject({ 'fill-opacity': 0.8, 'fill-color': '#b8dcf7' });
    expect(dark.layers[0].paint).toMatchObject({ 'fill-opacity': 0.8, 'fill-color': '#112840' });
    expect(light.layers[1].paint).toMatchObject({
      'line-width': 2,
      'line-opacity': ['interpolate', ['linear'], ['zoom'], 4, 0.22, 9, 1],
    });
    expect(light.layers[2].layout).toEqual(style.layers[2].layout);
    expect(light.layers[4]).toBe(style.layers[4]);
  });

  it.each([
    ['zh-Hans', 'name:zh-Hans'],
    ['zh-Hant', 'name:zh-Hant'],
    ['zh-TW', 'name:zh-Hant'],
  ])('prefers %s names with local fallback while retaining house numbers and highway shields', (lang, field) => {
    const { layers } = photoMapStyle(style, false, lang);
    expect(layers[2].layout).toMatchObject({
      'text-field': ['coalesce', ['get', field], ['get', 'pgf:name'], ['get', 'name'], ['get', 'name:en']],
    });
    expect(layers[3]).toBe(style.layers[3]);
    expect(layers[5]).toBe(style.layers[5]);
  });

  it('leaves a custom style, another vector source and raster tiles unchanged', () => {
    for (const other of [
      { ...style, name: 'Custom' },
      { ...style, sources: { vector: { type: 'vector', url: '/custom' } } },
      { ...style, sources: { vector: { type: 'raster', tiles: ['/tiles/{z}/{x}/{y}'] } } },
    ] satisfies StyleSpecification[]) {
      expect(photoMapStyle(other, false, 'zh-Hans')).toBe(other);
    }
  });
});
