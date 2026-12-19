import { MediaType } from '#lib/constants.ts';
import { duplicateIndex, singleTag } from './tag-duplicates.ts';

const tags = [
  { id: 'a', value: '自然/猫咪' },
  { id: 'b', value: '家庭/猫猫' },
];
const albums = [
  { id: '1', name: '海边', conditions: { tagIds: ['a'] } },
  { id: '2', name: '旅行', conditions: { anyOf: [{ city: '深圳' }, { tagIds: ['b', 'a'] }] } },
];
const index = duplicateIndex(tags, albums, [
  { id: '3', name: '深圳照片', tagId: 'a', conditions: { city: '深圳' }, enabled: false },
]);

it('区分名称、近义和目录，保留数字差异', () => {
  expect(index.hints({ kind: 'tag', name: '生活/猫咪' }).join(',')).toContain('自然/猫咪');
  expect(index.hints({ kind: 'tag', name: '猫' }).join(',')).toContain('近义');
  expect(index.hints({ kind: 'tag', name: ' 海 边 ' })).toEqual([expect.stringContaining('智能相簿')]);
  expect(index.findings().filter((x) => x.group === '标签相近')).toHaveLength(1);
  expect(duplicateIndex([{ id: 'x', value: '游戏４' }], [], []).hints({ kind: 'tag', name: '游戏5' })).toEqual([]);
});
it('单标签判定不忽略其他条件或空值', () => {
  expect(singleTag({ tagIds: ['a'], mediaType: MediaType.Video })).toEqual({ id: 'a', media: 'video' });
  expect(singleTag({ tagIds: ['a'], rating: null })).toBeUndefined();
  expect(singleTag({ tagIds: ['a'], anyOf: [{ city: '深圳' }] })).toBeUndefined();
  expect(singleTag({ tagIds: ['a', 'b'] })).toBeUndefined();
  expect(singleTag({ tagIds: null })).toBeUndefined();
  expect(index.hints({ kind: 'album', name: '', conditions: { tagIds: ['a'] } }).join(',')).toContain('直接查看');
});
it('分支和标签顺序不影响提示，排除自身且不改写条件', () => {
  const before = JSON.stringify(albums);
  const conditions = { anyOf: [{ tagIds: ['a', 'b'] }, { city: '深圳' }] };
  expect(index.hints({ kind: 'album', name: '', conditions }).join(',')).toContain('条件相同');
  expect(index.hints({ kind: 'album', id: '2', name: '旅行', conditions })).toEqual([]);
  expect(index.hints({ kind: 'album', name: '', conditions: { city: '深圳', tagIds: ['a', 'b'] } })).toEqual([]);
  expect(JSON.stringify(albums)).toBe(before);
});
it('已暂停的同条件富化仍可识别，区分不同目标', () => {
  const draft = { kind: 'rule' as const, name: '新规则', conditions: { city: '深圳' } };
  expect(index.hints({ ...draft, tagId: 'a' }).join(',')).toContain('已暂停');
  expect(index.hints({ ...draft, tagId: 'a' }).join(',')).toContain('目标和条件相同');
  expect(index.hints({ ...draft, tagId: 'b' }).join(',')).toContain('自然/猫咪');
});
