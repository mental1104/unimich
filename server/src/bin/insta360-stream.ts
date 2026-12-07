import { renderInsta360Stream } from 'src/utils/insta360-stream.js';

// 仅由显式播放接口在共享 OS 锁内启动，文件位置来自服务器已授权资产查询。
const [root, key, input] = process.argv.slice(2);
if (!root || !/^[a-f0-9]{64}$/.test(key ?? '') || !input) throw new Error('Invalid stream worker arguments');
await renderInsta360Stream({ root, key, input }).catch(() => {
  process.stderr.write(`Insta360 stream failed key=${key}\n`);
  process.exitCode = 1;
});
