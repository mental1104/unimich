/** 在仓库外复制已通过的真实证据，逐项破坏正文/顺序/隔离，确认比较器拒绝；不连接服务或修改原证据。 */
import fs from'node:fs';import{createHash}from'node:crypto';import assert from'node:assert/strict';import{resolve,dirname}from'node:path';import{fileURLToPath}from'node:url';import{spawnSync}from'node:child_process';
const[sourcePath,candidatePath,outputArg]=process.argv.slice(2),repo=resolve(dirname(fileURLToPath(import.meta.url)),'../../..');assert(sourcePath?.startsWith('/')&&candidatePath?.startsWith('/')&&outputArg?.startsWith('/'));const output=resolve(outputArg);assert(!output.startsWith(repo+'/')&&output!==repo&&!fs.existsSync(output));fs.mkdirSync(output,{recursive:true,mode:0o700});const source=JSON.parse(fs.readFileSync(sourcePath)),candidate=JSON.parse(fs.readFileSync(candidatePath));assert(source.assertionsPassed&&candidate.assertionsPassed);const frames=JSON.parse(fs.readFileSync(candidate.evidence+'/socket-frames.json')),results=[];
/** first 找到实际V2事件，不生成一个与原服务无关的替身载荷。 */
function first(rows){const row=rows.find(v=>v.event==='AssetUploadReadyV2');assert(row);return row;}
// 原证据摘要在反例前后核对，确认所有破坏仅发生在新副本。
const originalFiles=[sourcePath,candidatePath,...['worker-media-proofs.json','worker-input-proofs.json','http.json','socket-frames.json'].map(v=>candidate.evidence+'/'+v)],originalDigests=new Map(originalFiles.map(path=>[path,createHash('sha256').update(fs.readFileSync(path)).digest('hex')]));
const changes=[
 ['missing-width',rows=>{delete first(rows).args[0].asset.width;}],
 ['checksum-changed',rows=>{first(rows).args[0].asset.checksum='AAAAAAAAAAAAAAAAAAAAAAAAAAA=';}],
 ['exif-type-changed',rows=>{first(rows).args[0].exif.orientation=123;}],
 ['unknown-field-added',rows=>{first(rows).args[0].asset.unexpected='must-remain-visible';}],
 ['cross-user-role',rows=>{first(rows).role='b';}],
 ['created-at-changed',rows=>{first(rows).args[0].asset.createdAt='1970-01-01T00:00:00.000Z';}],
 ['updated-at-outside-window',rows=>{const row=rows.find(v=>v.event==='on_upload_success');row.args[0].updatedAt='1970-01-01T00:00:00.000Z';}],
 ['same-role-event-order',rows=>{const at=rows.findIndex(v=>v.event==='on_upload_success'),next=rows.findIndex((v,i)=>i>at&&v.role===rows[at].role&&v.event==='AssetUploadReadyV2');assert(next>at);[rows[at],rows[next]]=[rows[next],rows[at]];}],
];
for(const[name,change]of changes){const dir=output+'/'+name;fs.mkdirSync(dir,{mode:0o700});for(const file of['worker-media-proofs.json','worker-input-proofs.json','http.json'])fs.copyFileSync(candidate.evidence+'/'+file,dir+'/'+file);const corrupted=structuredClone(frames);change(corrupted);fs.writeFileSync(dir+'/socket-frames.json',JSON.stringify(corrupted));fs.writeFileSync(dir+'/summary.json',JSON.stringify({...candidate,evidence:dir}));const p=spawnSync(process.execPath,[repo+'/server/test/compatibility/compare-worker-upload-events.mjs',sourcePath,dir+'/summary.json'],{encoding:'utf8',maxBuffer:8*1024*1024});fs.writeFileSync(dir+'/comparison.stdout',p.stdout);fs.writeFileSync(dir+'/comparison.stderr',p.stderr);assert.equal(p.status,1,'Corrupted evidence was not rejected: '+name);results.push({name,rejected:true,exitCode:p.status});}
for(const[path,digest]of originalDigests)assert.equal(createHash('sha256').update(fs.readFileSync(path)).digest('hex'),digest,'Original evidence changed');
fs.writeFileSync(output+'/summary.json',JSON.stringify({kind:'worker_upload_comparer_negative_observations',originalEvidenceUnchanged:true,originalDigestsVerified:true,serviceCalls:0,cases:results.length,results},null,2));console.log(JSON.stringify({rejected:results.length,serviceCalls:0,evidence:output+'/summary.json'}));
