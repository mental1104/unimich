/** 在仓库外复制本轮证据并制造错误，验证比较器拒绝差异；不调用服务，不修改原始证据。 */
import assert from'node:assert/strict';import fs from'node:fs';import{resolve,dirname}from'node:path';import{fileURLToPath}from'node:url';import{spawnSync}from'node:child_process';import{createHash}from'node:crypto';
const [source,candidate,destination]=process.argv.slice(2);for(const path of[source,candidate,destination])assert(path?.startsWith('/'));assert.notEqual(resolve(destination),resolve(candidate));assert(!fs.existsSync(destination),'Negative evidence destination must be new');fs.mkdirSync(destination,{recursive:true,mode:0o700});const script=resolve(dirname(fileURLToPath(import.meta.url)),'compare-sync-additional.mjs');
/** digest 计算原始证据的摘要，确认所有反例只改副本。 */
function digest(path){return createHash('sha256').update(fs.readFileSync(resolve(path,'http.json'))).digest('hex');}
const before=digest(candidate),original=JSON.parse(fs.readFileSync(resolve(candidate,'http.json')));
/** frame 在指定label寻找type帧；场景缺失时拒绝制造无效的反例。 */
function frame(records,label,type){const result=records.find(r=>r.label===label)?.frames.find(f=>f.type===type);assert(result,'Missing mutation fixture');return result;}
const mutations=[
 ['birth-date-format',records=>{frame(records,'initial-PeopleV1','PersonV1').data.birthDate='1970-01-02';}],
 ['checksum',records=>{frame(records,'initial-PartnerAssetsV2','PartnerAssetV2').data.checksum='invalid';}],
 ['unknown-field',records=>{frame(records,'initial-AssetEditsV1','AssetEditV1').data.extra=true;}],
 ['json-value-type',records=>{frame(records,'initial-UserMetadataV1','UserMetadataV1').data.value='wrong';}],
 ['valid-but-wrong-cursor',records=>{frame(records,'initial-PeopleV1','PersonV1').ack='PersonV1|'+frame(records,'initial-StacksV1','StackV1').ack.split('|')[1];}],
 ['sql-timestamp-mismatch',records=>{frame(records,'initial-StacksV1','StackV1').data.createdAt='1970-01-02T00:00:00.000Z';}],
 ['missing-frame',records=>{const record=records.find(r=>r.label==='initial-MemoriesV2');record.frames.splice(0,1);}],
 ['frame-order',records=>{const record=records.find(r=>r.label==='initial-MemoriesV2');[record.frames[0],record.frames[1]]=[record.frames[1],record.frames[0]];}],
 ['backfill-complete',records=>{const record=records.find(r=>r.label==='late-share-backfill');const index=record.frames.findIndex(f=>f.type==='SyncAckV1');assert(index>=0);record.frames.splice(index,1);}]
];const results=[];
for(const [name,mutate]of mutations){const path=resolve(destination,name);fs.mkdirSync(path,{mode:0o700});for(const file of['summary.json','fixtures.json'])fs.copyFileSync(resolve(candidate,file),resolve(path,file));const records=structuredClone(original);mutate(records);fs.writeFileSync(resolve(path,'http.json'),JSON.stringify(records),{mode:0o600});const result=spawnSync(process.execPath,[script,source,path],{encoding:'utf8'});fs.writeFileSync(resolve(path,'comparer.log'),result.stdout+result.stderr,{mode:0o600});assert.equal(result.signal,null);assert.notEqual(result.status,0,'Comparer accepted mutation '+name);results.push({name,rejected:true});}
assert.equal(digest(candidate),before);const summary={kind:'additional_sync_comparer_negative_evidence',cases:results.length,allRejected:true,originalEvidenceUnchanged:true,serviceCalls:0,results};fs.writeFileSync(resolve(destination,'summary.json'),JSON.stringify(summary,null,2));console.log(JSON.stringify(summary,null,2));
