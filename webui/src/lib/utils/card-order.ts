export type InsertSide = 'before' | 'after';
export type MoveCard = (source: string, target: string, side?: InsertSide) => void;

export function orderCards<T extends { id: string }>(cards: T[], order: string[]) {
  const rank = new Map(order.map((id, index) => [id, index]));
  return [...cards].sort((a, b) => (rank.get(a.id) ?? order.length) - (rank.get(b.id) ?? order.length));
}

// 仅替换筛选结果所占的位置，保留其他分组、暂未加载的卡片以及搜索隐藏项。
export function moveCard(order: string[], visible: string[], source: string, target: string, side?: InsertSide) {
  const from = visible.indexOf(source);
  const to = visible.indexOf(target);
  if (from === -1 || to === -1 || from === to) return order;
  const reordered = [...visible];
  reordered.splice(from, 1);
  const insertion = side ? reordered.indexOf(target) + Number(side === 'after') : to;
  reordered.splice(insertion, 0, source);
  const ids = new Set(visible);
  let cursor = 0;
  return [...new Set([...order, ...visible])].map((id) => (ids.has(id) ? reordered[cursor++] : id));
}

export function cardReorder(container: HTMLElement, move: MoveCard | undefined) {
  let source: HTMLElement | undefined;
  let target: HTMLElement | undefined;
  const item = (event: Event) =>
    event.target instanceof Element ? event.target.closest<HTMLElement>('[data-order-id],[data-order-target]') : null;
  function insertSide(card: HTMLElement | null, event: DragEvent): InsertSide | undefined {
    const section = '[data-order-target],[data-order-section]';
    const group = card?.closest(section);
    if (!card?.dataset.orderId || !group || group === source?.closest(section)) return;
    const rect = card.getBoundingClientRect();
    if (card.tagName === 'TR') return event.clientY < rect.top + rect.height / 2 ? 'before' : 'after';
    const left = event.clientX < rect.left + rect.width / 2;
    return left === (getComputedStyle(card).direction === 'rtl') ? 'after' : 'before';
  }
  function clearTarget() {
    if (target) delete target.dataset.insertSide;
    target?.classList.remove('ring-2', 'ring-primary');
    target = undefined;
  }
  function reset() {
    source?.classList.remove('opacity-50');
    source = undefined;
    clearTarget();
  }
  function start(event: DragEvent) {
    if (event.target instanceof HTMLInputElement) return;
    const card = item(event);
    if (!move || !card?.dataset.orderId || !event.dataTransfer) return;
    source = card;
    event.dataTransfer.clearData();
    event.dataTransfer.setData('application/x-immich-card', card.dataset.orderId);
    event.dataTransfer.effectAllowed = 'move';
    source.classList.add('opacity-50');
  }
  function over(event: DragEvent) {
    if (!source) return;
    event.preventDefault();
    const card = item(event);
    const side = insertSide(card, event);
    if (card === target && side === target?.dataset.insertSide) return;
    clearTarget();
    if (card && card !== source) {
      target = card;
      if (side) card.dataset.insertSide = side;
      else card.classList.add('ring-2', 'ring-primary');
    }
  }
  function drop(event: DragEvent) {
    if (!source) return;
    event.preventDefault();
    event.stopPropagation();
    const from = source.dataset.orderId;
    const card = item(event);
    const side = insertSide(card, event);
    const destination = card?.dataset;
    const to = destination?.orderId ?? destination?.orderTarget;
    reset();
    if (from && to && from !== to) move?.(from, to, side);
  }
  function key(event: KeyboardEvent) {
    if (event.target instanceof HTMLInputElement) return;
    if (!move || !event.altKey || !['ArrowLeft', 'ArrowRight', 'ArrowUp', 'ArrowDown'].includes(event.key)) return;
    const card = item(event);
    const next = ['ArrowLeft', 'ArrowUp'].includes(event.key) ? card?.previousElementSibling : card?.nextElementSibling;
    const to = next instanceof HTMLElement ? next.dataset.orderId : undefined;
    if (card?.dataset.orderId && to) {
      event.preventDefault();
      move(card.dataset.orderId, to);
    }
  }
  const controller = new AbortController();
  const options = { signal: controller.signal };
  container.addEventListener('dragstart', start, options);
  container.addEventListener('dragover', over, options);
  container.addEventListener('drop', drop, options);
  container.addEventListener('dragend', reset, options);
  container.addEventListener('keydown', key, options);
  return {
    update(next: MoveCard | undefined) {
      reset();
      move = next;
    },
    destroy() {
      reset();
      controller.abort();
    },
  };
}
