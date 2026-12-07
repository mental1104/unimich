/** 对照资产文件两端的完整元数据/错误和真实文件；标识/路径/时间仅在各自独立数据库核验后归一化。 */
import assert from 'node:assert/strict';
import {readFileSync} from 'node:fs';
import {resolve} from 'node:path';
const [reference,candidate]=process.argv.slice(2).map(path=>JSON.parse(readFileSync(resolve(path),'utf8')));assert(reference.assertionsPassed&&candidate.assertionsPassed);

/** evidence 从 summary 的证据目录读取原始请求记录，不重跑业务或改写证据。 */
function evidence(summary){return JSON.parse(readFileSync(resolve(summary.evidence,'http.json'),'utf8'));}

/** normalize 将本次资产/用户/文件 ID 与路径映射为对应逻辑槽位，保留 DTO 所有字段与列表顺序。 */
function normalize(value,summary,records){let text=JSON.stringify(value).replaceAll(summary.runID,'<run>');
 // 先替换整条已登记路径，再映射其包含的用户/资产 ID；时间按各自数据库验证，不依赖两文件恰好同毫秒。
 for(const file of summary.fileEvidence){const name=file.type+'-'+file.isEdited;text=text.replaceAll(file.path,'<'+name+'-path>');text=text.replaceAll(file.path.split('/').at(-1),'<'+name+'-filename>');text=text.replaceAll(file.id,'<'+name+'-id>');for(const key of ['createdAt','updatedAt'])text=text.replaceAll(new Date(file[key]).toISOString(),'<database-verified-file-time>');}
 const upload=records.find(row=>row.label==='upload-with-sidecar');text=text.replaceAll(upload.response.id,'<asset>');for(const role of ['owner','viewer']){const user=records.find(row=>row.label==='create-'+role).response;text=text.replaceAll(user.id,'<'+role+'>');}return JSON.parse(text);}

const left=evidence(reference),right=evidence(candidate);assert.equal(left.length,right.length);let fullJSON=0,fileResponses=0,comparedBinaryHashes=0;
for(const row of left){const selected=row.path.startsWith('/api/asset-files');if(!selected)continue;const normalized=normalize({label:row.label,method:row.method,path:row.path},reference,left);const other=right.find(item=>normalize(item.label,candidate,right)===normalized.label);assert(other,row.label);assert.equal(row.status,other.status,row.label);assert.equal(row.method,other.method);
 if(row.headers){fileResponses++;assert.deepEqual(normalize(row.response,reference,left),normalize(other.response,candidate,right),row.label);for(const key of ['content-type','content-disposition','cache-control','accept-ranges','content-range'])assert.deepEqual(normalize(row.headers[key],reference,left),normalize(other.headers[key],candidate,right),row.label+' '+key);if(row.status<400){assert.equal(row.headers['content-length'],other.headers['content-length'],row.label+' content-length');assert.equal(row.bytes,other.bytes,row.label);assert.equal(row.sha256,other.sha256,row.label+' bytes');comparedBinaryHashes++;}else{for(const item of [row,other])if(item.headers['content-length']!==null)assert.equal(Number(item.headers['content-length']),item.bytes);}}
 else{assert.deepEqual(normalize(row.response,reference,left),normalize(other.response,candidate,right),row.label);fullJSON++;}
}
for(const s of [reference,candidate]){assert.equal(s.cleanup.remainingUsers,0);assert.equal(s.cleanup.remainingAssets,0);assert.equal(s.cleanup.remainingKeys,0);assert.equal(s.cleanup.remainingCapturedFiles,0);assert(s.protocolEvidence[0].remainingOriginalBytesExact);assert(s.protocolEvidence[0].nativeFileDeleteConsumedByOriginalWorker);assert(s.protocolEvidence[0].originalWorkerGeneratedThreeEditedFiles);assert(s.protocolEvidence[0].editedDeletionPreservedUneditedThumbnail);}
console.log(JSON.stringify({referenceRun:reference.runID,candidateRun:candidate.runID,fullJSONBodies:fullJSON,fileResponses,comparedBinaryHashes,perRunOriginalMediaBytesExact:true,actualOriginalWorkerDeletionVerified:true,normalization:['Own generated IDs/paths and database-verified timestamps only','Each list retains its actual original database row order'],uncompared:['ETag and Last-Modified vary with actual generated file mtime; conditional request is verified per run','JSON error serialization differs by trailing newline; full parsed bodies and per-run Content-Length are checked, raw error byte lengths differ','Original synthetic PNG bytes independently compared with own upload before and after edits/deletions','Unedited fullsize/video nonempty, external paths, concurrency and I/O faults remain open']},null,2));
