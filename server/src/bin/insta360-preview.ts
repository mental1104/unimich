import { renderInsta360Preview } from 'src/utils/insta360-preview.js';

// 仅由服务端在 flock 持锁期间调用；输入路径来自已授权资产查询，运行时不输出原片信息。
const [root, key, input] = process.argv.slice(2);
if (!root || !/^[a-f0-9]{64}$/.test(key ?? '') || !input) throw new Error('Invalid preview worker arguments');
await renderInsta360Preview({ root, key, input }).catch(() => {
  process.stderr.write(`Insta360 preview failed key=${key}\n`);
  process.exitCode = 1;
});
