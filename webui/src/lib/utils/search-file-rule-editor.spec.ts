import { QueryType } from '#lib/constants.ts';
import { createSearchRule } from '#lib/utils/search-rule-editor.ts';
import { expect, it } from 'vitest';

it('creates file rules in the saved-search editor using the same persistent shapes', () => {
  expect(
    createSearchRule('fileName', 'GameA_\nGameB_', 'eq', QueryType.SMART, { operator: 'endsWith', recursive: true }),
  ).toEqual({ fileName: { operator: 'endsWith', values: ['GameA_', 'GameB_'] } });
  expect(
    createSearchRule('directory', '/library/Steam/', 'eq', QueryType.SMART, {
      operator: 'startsWith',
      recursive: false,
    }),
  ).toEqual({ directory: { path: '/library/Steam', recursive: false } });
});
it.each(['fileName', 'directory'] as const)('rejects null characters in %s', (field) => {
  expect(() => createSearchRule(field, '/a\0b', 'eq', QueryType.SMART)).toThrow();
});
it('rejects excessive filename alternatives and unsafe directory input', () => {
  expect(() =>
    createSearchRule('fileName', Array.from({ length: 21 }, (_, i) => String(i)).join('\n'), 'eq', QueryType.SMART),
  ).toThrow();
  expect(() => createSearchRule('directory', '/a/../b', 'eq', QueryType.SMART)).toThrow();
});
