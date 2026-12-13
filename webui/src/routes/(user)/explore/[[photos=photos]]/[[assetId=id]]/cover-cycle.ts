import { shuffle } from 'lodash-es';

// 只记录已经展示的 ID，提前加载的下一张不算已看。候选变化时保留仍在主题中的进度。
export function coverCycle(ids: string[], history: string[] = [], priority?: string) {
  const pool = [...new Set(ids)];
  let shown = history.filter((id) => pool.includes(id));
  let last = shown.at(-1);
  let remaining = shuffle(pool.filter((id) => !shown.includes(id)));
  if (priority && remaining.includes(priority)) remaining = [priority, ...remaining.filter((id) => id !== priority)];
  return {
    get history() {
      return shown;
    },
    draw() {
      if (remaining.length === 0) {
        remaining = shuffle(pool);
        if (remaining.length > 1 && remaining[0] === last) remaining.push(remaining.shift()!);
      }
      last = remaining.shift();
      return last;
    },
    show(id: string) {
      if (shown.length >= pool.length) shown = [];
      shown.push(id);
    },
  };
}
