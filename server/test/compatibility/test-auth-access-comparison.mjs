/** 用公开合成证据副本验证比较器拒绝错正文、错权限、错日期、错原片及缺失会话；原证据始终只读。 */
import fs from 'node:fs';import assert from 'node:assert/strict';import {createHash} from 'node:crypto';import {spawnSync} from 'node:child_process';import {dirname,resolve} from 'node:path';import {fileURLToPath} from 'node:url';
const [source,candidate,output]=process.argv.slice(2);assert([source,candidate,output].every(v=>v?.startsWith('/')));
const parent=fs.mkdtempSync(dirname(output)+'/comparison-negative1970-'),summary=JSON.parse(fs.readFileSync(candidate)),checks=[],comparer=resolve(dirname(fileURLToPath(import.meta.url)),'compare-auth-access-responses.mjs');fs.chmodSync(parent,0o700);
/** originalDigests 核对两端所有被读文件，确保副本破坏和比较未改原证据任何字节。 */
function originalDigests(){return Object.fromEntries([source,candidate].flatMap(path=>['summary.json','http.json','fixtures.json'].map(name=>{const file=dirname(path)+'/'+name;return[file,createHash('sha256').update(fs.readFileSync(file)).digest('hex')];})));}
const before=originalDigests();
/** reject 在自有副本修改label指定回执；必须因预期验证失败或指定正文差异拒绝，不把任意进程失败当成功。 */
function reject(name,label,mutate,reason){
 const directory=parent+'/'+name;fs.mkdirSync(directory);for(const file of ['http.json','fixtures.json'])fs.copyFileSync(dirname(candidate)+'/'+file,directory+'/'+file);
 const rows=JSON.parse(fs.readFileSync(directory+'/http.json')),row=rows.find(v=>v.label===label);assert(row);mutate(row,rows);fs.writeFileSync(directory+'/http.json',JSON.stringify(rows));fs.writeFileSync(directory+'/summary.json',JSON.stringify({...summary,evidence:directory}));const time=fs.statSync(candidate);fs.utimesSync(directory+'/summary.json',time.atime,time.mtime);
 const result=spawnSync(process.execPath,[comparer,source,directory+'/summary.json'],{encoding:'utf8',maxBuffer:8*1024*1024});assert.notEqual(result.status,0,'Damaged access evidence accepted: '+name);
 if(reason)assert.match(result.stderr,reason,'Unrelated failure: '+name);else{const report=JSON.parse(result.stdout);assert.equal(report.passed,false);assert(report.differences.some(v=>v.label===label),'Expected wire response difference missing');}
 checks.push({case:name,rejected:true});
}
try{
 reject('missing-regex-detail','pin-invalid-short',row=>{delete row.response.errors;});
 reject('wrong-key-permission','keys-persisted',row=>{row.response.permissions=['all'];},/Wire field differs from SQL: permissions/);
 reject('wrong-key-date','keys-create-limited',row=>{row.response.createdAt=new Date(Date.parse(row.response.createdAt)+1).toISOString();},/Wire date differs from SQL/);
 reject('wrong-original-bytes','pin-main-read',row=>{row.response.sha256='0'.repeat(64);});
 reject('missing-elevated-session','pin-peer-elevated',row=>{row.snapshot.sessions=row.snapshot.sessions.filter(v=>v.id!==row.authSessionId);},/Missing actual session for auth status/);
 reject('missing-core-request','sessions-cross-delete',(_,rows)=>{rows.splice(rows.findIndex(v=>v.label==='sessions-cross-delete'),1);},/Expected values to be strictly equal/);
 assert.deepEqual(originalDigests(),before,'Original access evidence changed');fs.writeFileSync(output,JSON.stringify({kind:'auth_access_comparison_negative_checks',checks,originalEvidenceUntouched:true},null,2)+'\n');console.log(JSON.stringify({negativeChecksPassed:checks.length,output}));
}finally{fs.rmSync(parent,{recursive:true});}
