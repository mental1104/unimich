import { expect, test } from 'vitest';
import { coverCycle } from './cover-cycle.ts';

test('every photo appears once per cycle, with no repeated boundary', () => {
  const pool = Array.from({ length: 200 }, (_, i) => String(i));
  const cycle = coverCycle([...pool, '1']);
  let previous: string | undefined;
  for (let i = 0; i < 3; i++) {
    const round: string[] = [];
    for (const _ of pool) {
      const id = cycle.draw()!;
      expect(id).not.toBe(previous);
      cycle.show(id);
      round.push(id);
      previous = id;
    }
    expect(round.toSorted()).toEqual(pool.toSorted());
  }
});
test('resume excludes shown and removed photos and prioritizes a new upload', () => {
  const cycle = coverCycle(['a', 'b', 'c'], ['x', 'a'], 'c');
  expect(cycle.draw()).toBe('c');
  cycle.show('c');
  expect(cycle.draw()).toBe('b');
  expect(coverCycle(['a', 'b', 'c'], cycle.history).draw()).toBe('b');
  expect(coverCycle([]).draw()).toBeUndefined();
  expect(coverCycle(['a'], ['a']).draw()).toBe('a');
});
