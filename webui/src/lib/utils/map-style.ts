import type { LayerSpecification, StyleSpecification } from 'maplibre-gl';

/** 仅调整 Immich 默认的矢量底图，保留管理员自定义样式、数据源和署名。 */
export function photoMapStyle(style: StyleSpecification, dark: boolean, language: string): StyleSpecification {
  const source = style.sources.vector;
  if (style.name !== 'Immich Map' || source?.type !== 'vector' || source.url !== 'https://tiles.immich.cloud/v1.json') {
    return style;
  }

  const water = dark ? '#112840' : '#b8dcf7';
  const land = dark ? '#262c35' : '#f4f4f0';
  const primary = dark ? '#dce4ef' : '#465464';
  const secondary = dark ? '#a6b2c5' : '#75828e';
  const traditional = /^zh[-_](Hant|HK|MO|TW)/i.test(language);

  const layers = style.layers.map((layer): LayerSpecification => {
    if (layer.type === 'background') {
      return { ...layer, paint: { ...layer.paint, 'background-color': water } };
    }
    if (!('source' in layer) || layer.source !== 'vector') {
      return layer;
    }

    if (layer.type === 'fill') {
      switch (layer.id) {
        case 'earth': {
          return { ...layer, paint: { ...layer.paint, 'fill-color': land } };
        }
        case 'water': {
          return { ...layer, paint: { ...layer.paint, 'fill-color': water } };
        }
        case 'landcover': {
          // 保留原图随缩放淡出的透明度，远景中降低植被、沙漠与城市的色差。
          return {
            ...layer,
            paint: {
              ...layer.paint,
              'fill-color': [
                'match',
                ['get', 'kind'],
                'barren',
                dark ? '#302f32' : '#f5f0e5',
                'urban_area',
                land,
                'glacier',
                dark ? '#313d4a' : '#ffffff',
                ['grassland', 'farmland', 'scrub'],
                dark ? '#293533' : '#e6efdf',
                dark ? '#243534' : '#d8eadc',
              ],
            },
          };
        }
      }
    } else if (layer.type === 'line') {
      if (layer['source-layer'] === 'water') {
        return { ...layer, paint: { ...layer.paint, 'line-color': water } };
      }
      if (layer['source-layer'] === 'boundaries') {
        return { ...layer, paint: { ...layer.paint, 'line-color': dark ? '#596674' : '#b5bdc6' } };
      }
      if (layer['source-layer'] === 'roads' && layer.paint?.['line-opacity'] === undefined) {
        return {
          ...layer,
          paint: { ...layer.paint, 'line-opacity': ['interpolate', ['linear'], ['zoom'], 4, 0.22, 9, 1] },
        };
      }
    } else if (layer.type === 'symbol' && layer.layout?.['text-field']) {
      // 路牌编号和门牌号也使用 text-field，只替换地名图层。
      const isName =
        layer.id.startsWith('places_') ||
        layer.id.startsWith('water_') ||
        layer.id.startsWith('roads_labels_') ||
        layer.id === 'earth_label_islands' ||
        layer.id === 'pois';
      if (!isName) {
        return layer;
      }
      const layout = { ...layer.layout };
      if (language.startsWith('zh')) {
        // 瓦片中的简繁译名有独立字段，缺少译名时保留当地名称。
        layout['text-field'] = [
          'coalesce',
          ['get', traditional ? 'name:zh-Hant' : 'name:zh-Hans'],
          ['get', 'pgf:name'],
          ['get', 'name'],
          ['get', 'name:en'],
        ];
      }
      if (layer['source-layer'] === 'places') {
        const city = layer.id === 'places_locality';
        return {
          ...layer,
          layout,
          paint: {
            ...layer.paint,
            'text-color': city ? primary : secondary,
            'text-halo-color': dark ? land : '#ffffff',
            'text-halo-width': 1.25,
          },
        };
      }
      return { ...layer, layout };
    }

    return layer;
  });

  return { ...style, layers };
}
