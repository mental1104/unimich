import { goto } from '$app/navigation';
import { page } from '$app/state';

type Layer = { review?: boolean; expanded?: boolean; detail?: string };

export function portraitLayer() {
  return (page.state as { portrait?: Layer }).portrait;
}

// 封面、复盘、放大和单图各占一层，筛选及选片只由当前历史项的快照保存。
export function openLayer(layer: Layer) {
  return goto(page.url.href, {
    shallow: true,
    reset: false,
    state: { ...page.state, portrait: { ...portraitLayer(), ...layer } },
  });
}
