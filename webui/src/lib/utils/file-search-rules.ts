import type { SearchFilter } from '#lib/types.ts';
import type { SearchFilter as ApiSearchFilter } from '@immich/sdk';

export type FileNameRule = { operator: 'contains' | 'startsWith' | 'endsWith'; values: string[] };
export type DirectoryRule = { path: string; recursive: boolean };
export type FileSearchRules = Pick<SearchFilter, 'fileName' | 'directory'>;

// 继续使用官方字符串操作符；在调用端转义字面量，不改变旧客户端已有的 LIKE 语义。
export const escapeSearchLiteral = (value: string) => value.replaceAll(/[\\%_]/g, (char) => `\\${char}`);
const unescapeSearchLiteral = (value: string) => value.replaceAll(/\\([\\%_])/g, '$1');
export const directoryPrefix = (path: string) => `${path.replace(/\/+$/, '')}/`;

// 只把开头的 /**/ 解释为任意层级。其余目录字符按字面量处理，保留完整斜杠边界。
function directoryPattern(path: string) {
  const prefix = directoryPrefix(path);
  return prefix.startsWith('/**/') && prefix.length > 4
    ? '%' + escapeSearchLiteral(prefix.slice(3))
    : escapeSearchLiteral(prefix);
}

export function fileSearchFilter(rules: FileSearchRules): ApiSearchFilter {
  const result: ApiSearchFilter = {};
  if (rules.fileName?.values.length) {
    const operator = rules.fileName.operator === 'contains' ? 'like' : rules.fileName.operator;
    // 放进独立 OR 组，统一文字搜索不能将严格文件名 like 提升为跨来源关键词。
    result.or = rules.fileName.values.map((value) => ({
      originalFileName: { [operator]: escapeSearchLiteral(value) },
    }));
  }
  if (rules.directory) {
    const prefix = directoryPattern(rules.directory.path);
    result.originalPath = { startsWith: prefix, ...(!rules.directory.recursive && { notLike: `${prefix}%/%` }) };
  }
  return result;
}

/** 只解释本界面生成的规范形式；不把外部通配符或复杂 OR 改写为另一条规则。 */
export function readFileSearchRules(filter?: ApiSearchFilter): FileSearchRules {
  const result: FileSearchRules = {};
  const branches = filter?.or;
  if (branches?.length && branches.length <= 20) {
    let selected: FileNameRule['operator'] | undefined;
    const values: string[] = [];
    for (const branch of branches) {
      if (Object.keys(branch).length !== 1 || !branch.originalFileName) break;
      const entries = Object.entries(branch.originalFileName);
      if (entries.length !== 1) break;
      const [key, raw] = entries[0];
      if (!['like', 'startsWith', 'endsWith'].includes(key) || typeof raw !== 'string') break;
      const operator = key === 'like' ? 'contains' : (key as FileNameRule['operator']);
      const value = unescapeSearchLiteral(raw);
      if (!value || escapeSearchLiteral(value) !== raw || (selected && selected !== operator)) break;
      selected = operator;
      values.push(value);
    }
    if (selected && values.length === branches.length) result.fileName = { operator: selected, values };
  }
  const path = filter?.originalPath;
  if (path && typeof path.startsWith === 'string') {
    const prefix = path.startsWith.startsWith('%/')
      ? '/**' + unescapeSearchLiteral(path.startsWith.slice(1))
      : unescapeSearchLiteral(path.startsWith);
    const canonical = directoryPattern(prefix);
    const keys = Object.keys(path);
    if (
      prefix.startsWith('/') &&
      prefix.endsWith('/') &&
      canonical === path.startsWith &&
      keys.every((key) => key === 'startsWith' || key === 'notLike') &&
      (path.notLike === undefined || path.notLike === `${canonical}%/%`)
    ) {
      result.directory = { path: prefix === '/' ? '/' : prefix.slice(0, -1), recursive: path.notLike === undefined };
    }
  }
  return result;
}
