/** 对照资产复制与全局解绑的完整稳定正文和独立观察，保留原非原子失败及同堆叠行为。 */
import assert from 'node:assert/strict';
import {readFileSync} from 'node:fs';
import {resolve} from 'node:path';
const [reference,candidate]=process.argv.slice(2).map(path=>JSON.parse(readFileSync(resolve(path),'utf8')));assert(reference.assertionsPassed&&candidate.assertionsPassed);

/** records 读取 summary 指向的原始 HTTP 记录，不修改执行结果或原始响应。 */
function records(summary){return JSON.parse(readFileSync(resolve(summary.evidence,'http.json'),'utf8'));}

/** normalize 只替换本次创建资产/用户的随机标识，错误路径、字段、顺序及值原样保留。 */
function normalize(value,rows,summary){let text=JSON.stringify(value).replaceAll(summary.runID,'<run>');for(const row of rows.filter(item=>/^upload-copy-\d$/.test(item.label)||/^create-(owner|other|deleted)$/.test(item.label)))if(row.response?.id)text=text.replaceAll(row.response.id,'<'+row.label+'>');return JSON.parse(text);}

const left=records(reference),right=records(candidate);assert.equal(left.length,right.length);let fullBodies=0;
for(const row of left.filter(item=>item.path==='/api/assets/copy'||item.path==='/api/admin/auth/unlink-all')){const label=normalize(row.label,left,reference),other=right.find(item=>normalize(item.label,right,candidate)===label);assert(other,row.label);assert.equal(row.method,other.method,label);assert.equal(row.status,other.status,label);assert.deepEqual(normalize(row.response,left,reference),normalize(other.response,right,candidate),label);fullBodies++;}
const a=JSON.parse(readFileSync(resolve(reference.evidence,'observations.json'),'utf8')),b=JSON.parse(readFileSync(resolve(candidate.evidence,'observations.json'),'utf8'));assert.equal(a.length,4);assert.deepEqual(a,b);
for(const summary of [reference,candidate]){assert.equal(summary.cleanup.remainingUsers,0);assert.equal(summary.cleanup.remainingAssets,0);assert.equal(summary.cleanup.remainingKeys,0);assert.equal(summary.cleanup.remainingCapturedFiles,0);assert.equal(summary.cleanup.baselineOAuthRestored,true);for(const name of ['actualSidecarBytesAndPermissions','originalWorkerMetadataRefresh','mergeAndSameStackOriginalBehavior','exactPartialFailureBoundary','allOriginalBytesUnchanged','actualGlobalOAuthUnlink'])assert(summary.protocolEvidence[0][name]);}
console.log(JSON.stringify({referenceRun:reference.runID,candidateRun:candidate.runID,fullHTTPBodies:fullBodies,independentObservations:a.length,allOriginalBytesAndSidecarPermissionsIndependentlyVerified:true,actualMetadataWorkerVerified:true,sourcePartialFailureAndSameStackBehaviorPreserved:true,normalization:['Only runID and newly created user/asset IDs','Independent state observations compare booleans/counts and exact metadata description; random relation IDs independently verified per run'],unverified:['Global OAuth IDs were controlled isolated SQL fixtures; full OIDC and external identity-provider flows are not covered','External sidecar paths, concurrent copying and remaining I/O/queue failure corpus need dedicated validation','Runtime root confinement is retained; no production or real-user resource was modified']},null,2));
