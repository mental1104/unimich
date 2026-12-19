// Run from ios/ with node Scripts/web-inventory.mjs > docs/web-inventory.md
import { execFileSync } from 'node:child_process';
import { readFileSync } from 'node:fs';
const git = (...args) => execFileSync('git', args, { cwd: '..', encoding: 'utf8' }).trim().split('\n');
const files = git('ls-files', 'webui/src').filter(f => /\.(ts|svelte)$/.test(f) && !/\.(test|spec)\./.test(f));
const changed = new Set(git('diff', '--name-only', 'b26d22a52', '--', 'webui/src'));
const source = f => readFileSync('../' + f, 'utf8');
const label = f => (changed.has(f) ? 'Δ ' : '') + '`' + f.slice('webui/src/'.length) + '`';
console.log(`# Web 页面与数据入口清单

由 ios/Scripts/web-inventory.mjs 生成，Δ 表示相对 12 月 17 日对照基线 b26d22a52 有变化。配合 [原生功能矩阵](web-mobile-parity.md) 使用。
列举页面直接依赖、查询模块的值导出、菜单与组件直接引用的 SDK 名称及 fetch 调用次数。静态文本扫描可能包含未调用的导入，无法解析动态路径、间接调用和服务端权限。所有条目均待运行验收。

## 页面与直接引用

| 页面 | 页面和同名加载器引用的 Svelte 组件或查询 |
| --- | --- |`);
const names = (text, re) => [...new Set([...text.matchAll(re)].map(m => m[1]))].sort().join(', ') || '—';
for (const f of files.filter(f => f.endsWith('/+page.svelte'))) {
  const loader = f.replace(/svelte$/, 'ts');
  const text = source(f) + (files.includes(loader) ? source(loader) : '');
  console.log('|', label(f), '|', names(text, /from ['"][^'"]*\/([^/'"]+\.(?:svelte|query\.ts))['"]/g), '|');
}
console.log(`
## 查询和写入

| 模块 | 具名导出 |
| --- | --- |`);
for (const f of files.filter(f => f.includes('/lib/queries/'))) {
  console.log('|', label(f), '|', names(source(f), /export (?:async )?(?:const|let|function|class) (\w+)/g), '|');
}
console.log(`
## 菜单、组件及其他直接数据入口

| 文件 | SDK 导入 | fetch 次数 |
| --- | --- | --- |`);
for (const f of files) {
  const text = source(f);
  const imports = [...text.matchAll(/import\s*\{([^{}]+)\}\s*from ['"]@immich\/sdk['"]/g)]
    .flatMap(m => m[1].split(',')).map(n => n.trim()).filter(n => n && !n.startsWith('type '));
  const count = text.match(/\bfetch\s*\(/g)?.length ?? 0;
  if (count || imports.length || /sidebar|menu/i.test(f) || (changed.has(f) && f.endsWith('.svelte'))) {
    console.log('|', label(f), '|', imports.join(', ') || '—', '|', count, '|');
  }
}
