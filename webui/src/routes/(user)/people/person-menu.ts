import { menuManager, type ActionItem } from '@immich/ui';

// 复用当前人物的三点菜单，仅在右键时创建定位点，避免为整页人物常驻额外节点。
export async function showPersonMenu(event: MouseEvent, items: ActionItem[], label: string) {
  if (event.type === 'contextmenu' && event instanceof PointerEvent && event.pointerType === 'touch') return;
  event.preventDefault();
  event.stopPropagation();
  const anchor = document.createElement('span');
  anchor.className = 'pointer-events-none fixed size-0';
  anchor.style.left = event.clientX + 'px';
  anchor.style.top = event.clientY + 'px';
  document.body.append(anchor);
  try {
    await menuManager.show({ target: anchor, items, 'aria-label': label });
  } finally {
    anchor.remove();
  }
}
