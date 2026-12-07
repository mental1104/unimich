/** 从归属明确的冻结 worker 提取原生静态 restic-proxy；输入私有 state/新输出目录，输出公开来源摘要，不读取环境或备份。 */
import assert from 'node:assert/strict';
import {execFileSync} from 'node:child_process';
import {createHash} from 'node:crypto';
import {chmodSync,existsSync,mkdirSync,readFileSync,writeFileSync} from 'node:fs';
import {dirname,resolve} from 'node:path';
import {fileURLToPath} from 'node:url';

const [stateArg,outArg]=process.argv.slice(2);
assert(stateArg?.startsWith('/')&&outArg?.startsWith('/'),'Absolute state/output required');
const state=resolve(stateArg),out=resolve(outArg),repo=resolve(dirname(fileURLToPath(import.meta.url)),'../../..');
assert(out!==repo&&!out.startsWith(repo+'/')&&!existsSync(out),'Use a new external output directory');
const identity=JSON.parse(readFileSync(state+'/identity.json','utf8'));
assert.equal(identity.project,'immich-contract-'+createHash('sha256').update(state).digest('hex').slice(0,10));
const name=identity.project+'-worker-1',container=JSON.parse(execFileSync('docker',['inspect',name]))[0];
assert.equal(container.Image,identity.worker);assert.equal(container.Config.Labels['com.docker.compose.project'],identity.project);
assert(container.State.Running&&container.Mounts.every(m=>m.Type==='volume'&&m.Name.startsWith(identity.project+'_')));
mkdirSync(out+'/usr/local/bin',{recursive:true});
const target=out+'/usr/local/bin/restic-proxy';
execFileSync('docker',['cp',name+':/usr/local/bin/restic-proxy',target]);chmodSync(target,0o755);
const bytes=readFileSync(target);
assert.equal(bytes.subarray(0,7).toString('hex'),'7f454c46020101','Require little-endian ELF64');
assert.equal(bytes.readUInt16LE(18),62,'Require x86_64');
const offset=Number(bytes.readBigUInt64LE(32)),size=bytes.readUInt16LE(54),count=bytes.readUInt16LE(56);
assert(size>=56&&offset+size*count<=bytes.length,'Invalid ELF program table');
for(let i=0;i<count;i++)assert(![2,3].includes(bytes.readUInt32LE(offset+i*size)),'Dynamic executable requires a separate dependency audit');
const receipt={sourceImage:container.Image,sourcePath:'/usr/local/bin/restic-proxy',bytes:bytes.length,sha256:createHash('sha256').update(bytes).digest('hex'),staticELF:true,containsNode:false,license:'FUTO Source First License 1.1; existing futo-backups notices retained'};
writeFileSync(out+'.source.json',JSON.stringify(receipt,null,2)+'\n');
console.log(JSON.stringify(receipt));
