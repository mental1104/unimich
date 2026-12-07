/** 比较冻结来源与独立 worker 的后台程序、媒体工具、构建资源和版权文件。
 * 输入两个不可变镜像 ID；仅启动断网只读一次性容器，不连接数据库、不挂载业务卷。
 * 排除本轮明确移除的 Web 与 CLI 链接，比较路径、内容、权限和原有符号链接；不输出程序正文。
 */
import assert from 'node:assert/strict';
import {execFileSync} from 'node:child_process';

const program = String.raw`
const fs=require('fs'),path=require('path'),crypto=require('crypto');
const roots=['/usr/src/app/server','/usr/lib/jellyfin-ffmpeg','/opt/insta360','/build','/licenses','/usr/local/lib','/usr/share/fonts','/usr/share/doc','/usr/share/common-licenses'];
const excluded=new Set(['/build/www','/usr/src/app/server/bin/immich']);
/** snapshot 只遍历固定镜像公共目录；记录软链接本身，不跟随到镜像外的挂载或读取环境。 */
function snapshot(root){const hash=crypto.createHash('sha256');let files=0,bytes=0;
 /** visit 将路径、类型、权限和内容纳入确定性摘要；顺序由显式排序固定。 */
 function visit(file){if(excluded.has(file))return;const info=fs.lstatSync(file);const relative=path.relative(root,file);if(info.isDirectory()){for(const name of fs.readdirSync(file).sort())visit(path.join(file,name));return;}hash.update(JSON.stringify([relative,info.mode&4095,info.isSymbolicLink()?'link':'file'])+'\n');if(info.isSymbolicLink())hash.update(fs.readlinkSync(file));else if(info.isFile()){const data=fs.readFileSync(file);hash.update(crypto.createHash('sha256').update(data).digest());bytes+=data.length;}else throw Error('Unexpected runtime file type');files++;}
 visit(root);return{sha256:hash.digest('hex'),files,bytes};}
const result=Object.fromEntries(roots.map(root=>[root,snapshot(root)]));
process.stdout.write(JSON.stringify(result));
`;

/** inspectSnapshot 通过指定镜像的 Node 只读计算摘要，容器由 --rm 回收，超时或任何异常直接失败。 */
function inspectSnapshot(image) {
  assert.match(image || '', /^sha256:[a-f0-9]{64}$/);
  return JSON.parse(execFileSync('docker', ['run', '--rm', '--read-only', '--network', 'none',
    '--cap-drop', 'ALL', '--security-opt', 'no-new-privileges:true', '--entrypoint', 'node', image, '-e', program],
  {encoding: 'utf8', timeout: 120000, maxBuffer: 1024 * 1024}));
}

const [source, candidate] = process.argv.slice(2);
const original = inspectSnapshot(source);
const result = inspectSnapshot(candidate);
assert.deepEqual(result, original, 'Worker runtime files differ from frozen source');
console.log(JSON.stringify({source, candidate, runtimeFilesUnchanged: true, trees: result}, null, 2));
