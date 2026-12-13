import { fileSearchFilter, readFileSearchRules } from '#lib/utils/file-search-rules.ts';
import { AssetTypeEnum } from '@immich/sdk';
import { expect, it } from 'vitest';

it.each(['contains', 'startsWith', 'endsWith'] as const)(
  'round-trips literal %s rules with directory boundaries',
  (operator) => {
    const rules = {
      fileName: { operator, values: ['GameA_', String.raw`B%\name`] },
      directory: { path: '/library/Steam', recursive: false },
    };
    const filter = fileSearchFilter(rules);
    expect(filter.or).toHaveLength(2);
    expect(filter.or?.[0].originalFileName).toEqual({
      [operator === 'contains' ? 'like' : operator]: String.raw`GameA\_`,
    });
    expect(filter.originalPath).toEqual({ startsWith: '/library/Steam/', notLike: '/library/Steam/%/%' });
    expect(readFileSearchRules(filter)).toEqual(rules);
  },
);
it('round-trips recursive and root folders without matching similarly named siblings', () => {
  expect(fileSearchFilter({ directory: { path: '/library/Steam///', recursive: true } }).originalPath).toEqual({
    startsWith: '/library/Steam/',
  });
  const root = { directory: { path: '/', recursive: false } };
  expect(readFileSearchRules(fileSearchFilter(root))).toEqual(root);
  expect(readFileSearchRules(fileSearchFilter({ directory: { path: '/library/A_%', recursive: true } }))).toEqual({
    directory: { path: '/library/A_%', recursive: true },
  });
});
it('does not reinterpret legacy LIKE wildcards or complex OR conditions', () => {
  expect(readFileSearchRules({ originalFileName: { like: 'Game_' } })).toEqual({});
  expect(readFileSearchRules({ or: [{ originalFileName: { startsWith: 'Game_' } }] })).toEqual({});
  expect(
    readFileSearchRules({ or: [{ originalFileName: { startsWith: 'Game' }, type: { eq: AssetTypeEnum.Image } }] }),
  ).toEqual({});
  expect(readFileSearchRules({ originalPath: { startsWith: '/library/Steam/', endsWith: '.jpg' } })).toEqual({});
});

it.each([true, false])('matches a complete directory at any depth (recursive %s)', (recursive) => {
  const rules = { directory: { path: '/**/snipaste', recursive } };
  const filter = fileSearchFilter(rules);
  expect(filter.originalPath).toEqual({ startsWith: '%/snipaste/', ...(!recursive && { notLike: '%/snipaste/%/%' }) });
  expect(readFileSearchRules(filter)).toEqual(rules);
});
it('escapes pattern characters in the directory name and keeps absolute roots literal', () => {
  expect(fileSearchFilter({ directory: { path: '/**/A_%', recursive: true } }).originalPath).toEqual({
    startsWith: String.raw`%/A\_\%/`,
  });
  expect(fileSearchFilter({ directory: { path: '/A/**/B', recursive: true } }).originalPath).toEqual({
    startsWith: '/A/**/B/',
  });
  expect(readFileSearchRules({ originalPath: { startsWith: '%/' } })).toEqual({});
});
