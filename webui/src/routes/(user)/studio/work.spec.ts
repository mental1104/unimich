import { expect, it } from 'vitest';
import { empty, groupsFor, progress } from './work.ts';

const group = (...members: string[]) => ({ members, id: 'group', coverId: members[0] });
it('only uses disjoint complete album groups, independent of order', () => {
  const ids = ['a', 'b', 'c'];
  expect(groupsFor(ids, [group('b', 'a'), group('a', 'c'), group('c', 'd'), group('c')])).toEqual([
    { key: 'a,b', ids: ['b', 'a'] },
  ]);
});
it('requires an explicit close, keeps finished scope on changes and reopens pending photos', () => {
  const items = groupsFor(['a', 'b'], [group('a', 'b')]);
  const work = empty();
  expect(progress([], work).ready).toBe(false);
  work.results['a,b'] = 'c';
  expect(progress(items, work).done).toBe(0);
  work.results['a,b'] = 'a';
  work.count = 1;
  expect(progress(items, work).status).toBe('ready');
  work.closed = true;
  const more = [...items, { key: 'c', ids: ['c'] }];
  expect(progress(more, work)).toMatchObject({ changed: true, status: 'done' });
  work.closed = false;
  expect(progress(more, work).status).toBe('active');
  work.results.c = 'skip';
  expect(progress(more, work).ready).toBe(true);
});
