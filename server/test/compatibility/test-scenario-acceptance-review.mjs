/** 用自有证据副本验证场景验收器确实拒绝过期镜像、缺边界、错正文、失败运行和缺新卷证据，不改原始证据或数据库。 */
import fs from 'node:fs';
import assert from 'node:assert/strict';
import {createHash} from 'node:crypto';
import {spawnSync} from 'node:child_process';
import {resolve,dirname} from 'node:path';
import {fileURLToPath} from 'node:url';
const [root,manifestPath,output]=process.argv.slice(2);assert([root,manifestPath,output].every(v=>v?.startsWith('/')));
const manifest=JSON.parse(fs.readFileSync(manifestPath)),sourceSummary=manifest['AUTH-01'].candidate,original=JSON.parse(fs.readFileSync(sourceSummary)),source=dirname(sourceSummary);
const temporary=fs.mkdtempSync(root+'/scenario-review-negative1970-');fs.chmodSync(temporary,0o700);
const reviewer=resolve(dirname(fileURLToPath(import.meta.url)),'review-scenario-acceptance.mjs'),checks=[];
/** originalDigests 固定原证据的全部被读字节，完成破坏副本检查后必须逐项保持一致。 */
function originalDigests(){return Object.fromEntries(['summary.json','http.json','fixtures.json','boundary.json','cleanup.json'].map(name=>[name,createHash('sha256').update(fs.readFileSync(source+'/'+name)).digest('hex')]));}
const initialDigests=originalDigests();
/** reject 将副本manifest交给真实评审器；必须因本项预期原因拒绝，且不能写出成功报告。 */
function reject(name,mutate,reason){
 const state=temporary+'/'+name,directory=state+'/runs/'+original.runID;fs.mkdirSync(directory,{recursive:true});
 const identity=JSON.parse(fs.readFileSync(root+'/signup-state-r296/identity.json'));identity.project='immich-contract-'+createHash('sha256').update(state).digest('hex').slice(0,10);fs.writeFileSync(state+'/identity.json',JSON.stringify(identity));
 for(const file of ['http.json','fixtures.json','boundary.json','cleanup.json'])fs.copyFileSync(source+'/'+file,directory+'/'+file);
 const summary={...original,evidence:directory};fs.writeFileSync(directory+'/summary.json',JSON.stringify(summary));mutate(directory,summary);
 const time=fs.statSync(sourceSummary);fs.utimesSync(directory+'/summary.json',time.atime,time.mtime);
 const input=structuredClone(manifest);input['AUTH-01'].candidate=directory+'/summary.json';const inputPath=state+'/manifest.json',report=state+'/report.json';fs.writeFileSync(inputPath,JSON.stringify(input));
 const result=spawnSync(process.execPath,[reviewer,root,inputPath,report],{encoding:'utf8',maxBuffer:4*1024*1024});
 assert.notEqual(result.status,0,'Damaged evidence accepted: '+name);assert.match(result.stderr,reason,'Rejected for unrelated reason: '+name);assert(!fs.existsSync(report),'Failed review wrote accepted report');checks.push({case:name,rejected:true,expectedReason:reason.source});
}
try{
 reject('old-image',(directory,summary)=>{summary.apiImage='sha256:'+'0'.repeat(64);fs.writeFileSync(directory+'/summary.json',JSON.stringify(summary));},/Evidence image differs/);
 reject('missing-invalid-email',directory=>{const path=directory+'/http.json',rows=JSON.parse(fs.readFileSync(path));fs.writeFileSync(path,JSON.stringify(rows.filter(v=>v.label!=='invalid-email')));},/Missing\/duplicate required case: invalid-email/);
 reject('altered-error-body',directory=>{const path=directory+'/http.json',rows=JSON.parse(fs.readFileSync(path));rows.find(v=>v.label==='invalid-email').response={message:'Synthetic altered validation envelope'};fs.writeFileSync(path,JSON.stringify(rows));},/Full response comparison failed/);
 reject('failed-summary',(directory,summary)=>{summary.assertionsPassed=false;fs.writeFileSync(directory+'/summary.json',JSON.stringify(summary));},/Incomplete\/failed evidence/);
 reject('missing-fresh-volume-boundary',()=>{},/Fresh install boundary missing/);
 assert.deepEqual(originalDigests(),initialDigests,'Original review evidence changed');
 fs.writeFileSync(output,JSON.stringify({kind:'scenario_review_negative_checks',checks,originalDigests:initialDigests,originalEvidenceUntouched:true},null,2)+'\n');console.log(JSON.stringify({negativeChecksPassed:checks.length,output}));
}finally{fs.rmSync(temporary,{recursive:true});}
