import { expect, it } from 'vitest';
import { albumBlocks, albumDrop, type DirectoryAlbum } from './album-directory.ts';
import { moveCard, orderCards } from './card-order.ts';

/** 只构造目录需要的标识和原组名，允许普通相簿与智能相簿交错。 */
function card(id: string, customGroupName: string) {
  return { id, customGroupName } as DirectoryAlbum;
}
const entries = [
  card('x', 'west'),
  card('a', 'east'),
  card('smart:b', 'east'),
  card('y', 'west'),
  card('c', 'east'),
  card('u', ''),
];
const directory = {
  categories: [],
  groups: [],
  headings: { x: 'one', y: 'two', a: 'one', 'smart:b': 'two', c: 'two' },
  headingOrders: { east: ['two', 'one'], west: ['one', 'two'] },
};

// 左栏顺序优先于全局相簿顺序，跨组同名标题各自独立。
it('expands the sidebar in order and matches each individual group', () => {
  const all = albumBlocks(entries, ['east', 'empty', 'west', ''], directory);
  expect(all.map((b) => b.name)).toEqual(['east', 'west', '']);
  expect(all.map((b) => b.sections.map((s) => s.albums.map((a) => a.id)))).toEqual([
    [['smart:b', 'c'], ['a']],
    [['x'], ['y']],
    [['u']],
  ]);
  for (const block of all) expect(albumBlocks(entries, [block.name], directory)).toEqual([block]);
});

// 只替换当前段的可见位置，切换视图后其他分组和未分组保持原样。
it('keeps the same order after a filtered drag and a view switch', () => {
  const ids = entries.map((a) => a.id);
  const order = moveCard(ids, ['smart:b', 'c'], 'c', 'smart:b');
  expect(order).toEqual(['x', 'a', 'c', 'y', 'smart:b', 'u']);
  const sorted = orderCards(entries, order);
  expect(albumBlocks(sorted, ['west', 'east'], directory)[1]).toEqual(albumBlocks(sorted, ['east'], directory)[0]);
  expect(albumBlocks(sorted, ['east'], directory)[0].sections[0].albums.map((a) => a.id)).toEqual(['c', 'smart:b']);
  expect(albumBlocks(entries, undefined, directory)[0].sections).toEqual([{ heading: '', albums: entries }]);
});

// 同名小标题也不能接受跨组拖动。同组跨段时只修改当前分组中的顺序。
it('rejects foreign targets and scopes cross-heading drops to the source group', () => {
  const blocks = albumBlocks(entries, ['east', 'west', ''], directory);
  expect(albumDrop(blocks, 'a', 'x')).toBeUndefined();
  expect(albumDrop(blocks, 'a', 'missing')).toBeUndefined();
  const drop = albumDrop(blocks, 'a', 'smart:b')!;
  expect(drop.to.heading).toBe('two');
  const order = moveCard(
    entries.map((a) => a.id),
    drop.visible.map((a) => a.id),
    'a',
    'smart:b',
    'after',
  );
  const updated = { ...directory, headings: { ...directory.headings, a: 'two' } };
  const sorted = orderCards(entries, order);
  const all = albumBlocks(sorted, ['east', 'west', ''], updated);
  expect(all[0]).toEqual(albumBlocks(sorted, ['east'], updated)[0]);
  expect(all[0].sections[0].albums.map((a) => a.id)).toEqual(['smart:b', 'a', 'c']);
  expect(all.slice(1)).toEqual(blocks.slice(1));
});
