import type { MoveCard } from '#lib/utils/card-order.ts';

// 标题和下方的封面或表格行都是落点。用手柄捕获指针，不启动相簿卡片的原生拖放。
export function headingReorder(handle: HTMLButtonElement, move: MoveCard) {
  const list = handle.closest<HTMLElement>('[data-heading-list]')!;
  const handles = () => [...list.querySelectorAll<HTMLButtonElement>('[data-heading-handle]')];
  let cancel: (() => void) | undefined;

  function key(event: KeyboardEvent) {
    if (!event.altKey || !['ArrowUp', 'ArrowDown'].includes(event.key) || cancel) return;
    event.preventDefault();
    event.stopPropagation();
    const items = handles();
    const next = items[items.indexOf(handle) + (event.key === 'ArrowUp' ? -1 : 1)];
    if (next) move(handle.dataset.headingHandle!, next.dataset.headingHandle!);
  }

  function start(event: PointerEvent) {
    if (!event.isPrimary || event.button !== 0 || cancel || handle.disabled) return;
    const items = handles();
    const from = items.indexOf(handle);
    const source = handle.dataset.headingHandle!;
    const group = list.dataset.headingList;
    if (from === -1 || items.length < 2) return;
    const controller = new AbortController();
    const options = { signal: controller.signal };
    const { pointerId, clientX, clientY } = event;
    handle.setPointerCapture(pointerId);
    let scroll = list.parentElement;
    while (scroll && !['auto', 'scroll'].includes(getComputedStyle(scroll).overflowY)) scroll = scroll.parentElement;
    const scroller = scroll ?? document.documentElement;
    const ghost = document.createElement('div');
    ghost.className =
      'pointer-events-none fixed z-50 max-w-[80vw] truncate rounded-lg bg-immich-primary px-3 py-1.5 text-sm font-semibold text-white shadow-lg';
    ghost.setAttribute('aria-hidden', 'true');
    ghost.textContent = source;
    const line = document.createElement('div');
    line.className = 'pointer-events-none fixed z-40 h-1 rounded-full bg-immich-primary dark:bg-immich-dark-primary';
    let frame = 0;
    let x = clientX,
      y = clientY;
    let to = -1;
    function place() {
      const area = list.getBoundingClientRect();
      const bounds = scroller.getBoundingClientRect();
      const top = Math.max(0, bounds.top),
        bottom = Math.min(innerHeight, bounds.bottom);
      ghost.style.left = Math.max(4, Math.min(x + 12, innerWidth - ghost.offsetWidth - 4)) + 'px';
      ghost.style.top = Math.max(4, y - ghost.offsetHeight - 8) + 'px';
      const rects = items.map((el) => el.getBoundingClientRect());
      const inside =
        x >= area.left && x <= area.right && y >= Math.max(area.top, top) && y <= Math.min(area.bottom, bottom);
      to = inside ? rects.findLastIndex((rect) => y >= rect.top - 4) : -1;
      const edge = rects[to > from ? to + 1 : to]?.top ?? area.bottom;
      line.hidden = to < 0 || to === from || edge < top || edge > bottom;
      line.style.cssText = 'left:' + area.left + 'px;top:' + (edge - 7) + 'px;width:' + area.width + 'px';
      if (to !== from && to >= 0)
        ghost.textContent = source + (to > from ? ' ↓ ' : ' ↑ ') + items[to].dataset.headingHandle;
      else ghost.textContent = source;
      // 长列表中按靠近滚动边缘的距离自动滚动，手指无需松开。
      const speed = y < top + 48 ? -Math.min(18, (top + 48 - y) / 2) : Math.min(18, Math.max(0, (y - bottom + 48) / 2));
      if (speed && x >= area.left && x <= area.right && y >= top && y <= bottom && !frame) {
        frame = requestAnimationFrame(() => {
          frame = 0;
          const before = scroller.scrollTop;
          scroller.scrollTop += speed;
          if (before !== scroller.scrollTop) place();
        });
      }
    }
    function stop() {
      controller.abort();
      cancelAnimationFrame(frame);
      ghost.remove();
      line.remove();
      handle.classList.remove('opacity-50');
      if (handle.hasPointerCapture(pointerId)) handle.releasePointerCapture(pointerId);
      cancel = undefined;
    }
    cancel = stop;
    handle.addEventListener(
      'pointermove',
      (e) => {
        if (e.pointerId !== pointerId) return;
        x = e.clientX;
        y = e.clientY;
        if (!ghost.isConnected) {
          if (Math.hypot(x - clientX, y - clientY) < 5) return;
          document.body.append(ghost, line);
          handle.classList.add('opacity-50');
        }
        place();
      },
      options,
    );
    handle.addEventListener(
      'pointerup',
      (e) => {
        if (e.pointerId !== pointerId) return;
        if (ghost.isConnected) {
          x = e.clientX;
          y = e.clientY;
          place();
        }
        stop();
        if (to >= 0 && to !== from && items[to].isConnected && !handle.disabled && group === list.dataset.headingList)
          move(source, items[to].dataset.headingHandle!);
      },
      options,
    );
    handle.addEventListener('lostpointercapture', stop, options);
    handle.addEventListener('pointercancel', stop, options);
    window.addEventListener('blur', stop, options);
    addEventListener(
      'keydown',
      (e) => {
        if (e.key === 'Escape') stop();
      },
      options,
    );
  }
  handle.addEventListener('pointerdown', start);
  handle.addEventListener('keydown', key);
  return {
    destroy() {
      cancel?.();
      handle.removeEventListener('pointerdown', start);
      handle.removeEventListener('keydown', key);
    },
  };
}
