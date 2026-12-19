// 在部署机从固定 Git 对象读取全部配方，包括没有扩展名的 NikonPC 文件。
// 执行 node webui/nikon-he/pack-recipes.mjs <本地克隆> > <私有目录>/recipes-v1.json
import { execFileSync } from 'node:child_process';
import { parseRecipe } from '../src/lib/components/asset-viewer/nikon/recipe.ts';

const revision = 'e3b71fb9f34437fdf7a4ac7a080303003217f9f2';
const directory = process.argv[2];
if (!directory) throw new Error('Nikon-Recipes checkout required');
const git = (...args) => execFileSync('git', ['-C', directory, ...args]);
const files = git('ls-tree', '-rz', revision).toString().split('\0').filter(Boolean);
const items = [];
const ids = new Set();
for (const line of files) {
  const [header, path] = line.split('\t');
  if (!/^10064[04] blob [0-9a-f]{40}$/.test(header) || /\.(md|txt)$|^\.gitignore$/i.test(path)) continue;
  const data = git('cat-file', 'blob', header.split(' ')[2]);
  const recipe = parseRecipe(Uint8Array.from(data).buffer);
  if (ids.has(recipe.id)) throw new Error('Duplicate recipe ' + path);
  ids.add(recipe.id);
  items.push({ path, data: data.toString('base64') });
}
if (items.length !== 282) throw new Error('Incomplete Nikon-Recipes collection');
process.stdout.write(JSON.stringify({ revision, items }));
