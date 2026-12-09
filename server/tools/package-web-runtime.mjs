/** 将显式现有Web构建复制到新镜像层，保留文件mtime和字节；只允许普通静态文件，不包含源码、Node模块或配置。 */
import fs from 'node:fs';
import path from 'node:path';
import assert from 'node:assert/strict';
import {createHash} from 'node:crypto';
const [source,output,receipt]=process.argv.slice(2);assert([source,output,receipt].every(v=>v?.startsWith('/')),'Absolute build/output/receipt required');assert(!fs.existsSync(output)&&!fs.existsSync(receipt),'Fresh output and receipt required');assert(fs.statSync(path.join(source,'index.html')).isFile(),'Built index.html required');
const files=[];
/** copy 只遍历当前构建目录；拒绝符号链接，逐文件记录摘要以核对打包后浏览器使用的实际资源。 */
function copy(relative){const from=path.join(source,relative),to=path.join(output,relative),stat=fs.lstatSync(from);assert(!stat.isSymbolicLink(),'Static build symlinks not permitted');if(stat.isDirectory()){fs.mkdirSync(to,{recursive:true});for(const name of fs.readdirSync(from).sort())copy(path.join(relative,name));return;}assert(stat.isFile(),'Regular public build file required');fs.copyFileSync(from,to);fs.chmodSync(to,0o644);fs.utimesSync(to,stat.atime,stat.mtime);const data=fs.readFileSync(to);files.push({name:relative,bytes:data.length,sha256:createHash('sha256').update(data).digest('hex')});}
copy('');fs.writeFileSync(receipt,JSON.stringify({kind:'existing_web_static_build',source,files,totalBytes:files.reduce((sum,file)=>sum+file.bytes,0)},null,2)+'\n');console.log(JSON.stringify({files:files.length,bytes:files.reduce((sum,file)=>sum+file.bytes,0)}));
