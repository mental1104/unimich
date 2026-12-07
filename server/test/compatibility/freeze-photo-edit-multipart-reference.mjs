/** 从冻结原Multer append-field生成顶层DTO字段类型参照；参数为全新仓库外目录，不运行API或读取个人数据。 */
import assert from 'node:assert/strict';
import fs from 'node:fs';
import {execFileSync} from 'node:child_process';
const [output]=process.argv.slice(2);assert(output?.startsWith('/')&&!fs.existsSync(output),'Fresh absolute output required');fs.mkdirSync(output,{recursive:true,mode:0o700});
const image='sha256:cbcc339d27998713a88421c80824bdb2b8e91f8a7966f326c1c9c3d301ceb754';
const script=String.raw`
const fs=require('fs'),path=require('path'),{createRequire}=require('module'),{createHash}=require('crypto');
const requireMulter=createRequire(require.resolve('multer')),append=requireMulter('append-field'),entry=requireMulter.resolve('append-field'),cases=[];
const suffixes=['','[]','[0]','[01]','[4294967295]','[999999999999999999999999999]','[x]','[x][]','[0][]','[0][x]','[x][0]','[][0]','[','[x','[x]tail','[x][','[x]]','[x][y]','[[x]','[]tail'];
/** 仅投影Zod可观察的顶层类型及合法字符串；不展开稀疏数组、遍历未知嵌套或改变原append-field实现。 */
function add(label,fields){const store=Object.create(null);for(const [key,value]of fields)append(store,key,value);const expected={};for(const key of ['editor','parentId','note']){const value=store[key],type=value===undefined?'undefined':Array.isArray(value)?'array':typeof value;expected[key]=type==='string'?{type,text:value}:{type};}cases.push({label,fields,expected});}
for(const key of ['editor','parentId','note'])for(let n=0;n<suffixes.length;n++){
 const suffix=suffixes[n];add(key+'-single-'+n,[[key+suffix,'first']]);
 add(key+'-scalar-first-'+n,[[key,'first'],[key+suffix,'second']]);
 add(key+'-scalar-last-'+n,[[key+suffix,'first'],[key,'second']]);
 add(key+'-array-first-'+n,[[key+'[]','first'],[key+suffix,'second']]);
 add(key+'-object-first-'+n,[[key+'[x]','first'],[key+suffix,'second']]);
}
add('separate-known-fields',[['editor','other'],['parentId','00000000-0000-4000-8000-000000000001'],['note','Synthetic']]);
add('unrelated-bracket-fields',[['editor','other'],['unused[0]','value'],['note','']]);
const sources=['index.js','lib/parse-path.js','lib/set-value.js'].map(name=>({name,sha256:createHash('sha256').update(fs.readFileSync(path.join(path.dirname(entry),name))).digest('hex')}));
const file='/out/reference.json';fs.writeFileSync(file,JSON.stringify({image:process.env.FROZEN_IMAGE,package:'append-field@1.0.0',sources,cases},null,2)+'\n');fs.chownSync(file,Number(process.env.OUTPUT_UID),Number(process.env.OUTPUT_GID));console.log(JSON.stringify({cases:cases.length}));
`;
execFileSync('docker',['run','--rm','--network','none','--read-only','--entrypoint','node','-w','/usr/src/app/server','-e',`OUTPUT_UID=${process.getuid()}`,'-e',`OUTPUT_GID=${process.getgid()}`,'-e',`FROZEN_IMAGE=${image}`,'-v',`${output}:/out`,image,'-e',script],{stdio:'inherit'});
