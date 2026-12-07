/** 回读已完成的原版/Go恢复下载证据，严格比较选定HTTP正文/头及逐条ZIP字节核验，不重跑或改写记录。 */
import assert from'node:assert/strict';import fs from'node:fs';import{resolve}from'node:path';
const[reference,candidate]=process.argv.slice(2).map(p=>JSON.parse(fs.readFileSync(resolve(p))));assert(reference.assertionsPassed&&candidate.assertionsPassed);
/** records 读取summary所指的完整HTTP回执，不从目标服务借用替代结果。 */
function records(summary){return JSON.parse(fs.readFileSync(resolve(summary.evidence,'http.json')));}
/** normalized 只按实际上传回执将随机资产ID映射到对应标签，保留错误正文、媒体摘要及所有选定头。 */
function normalized(row,all){let path=row.path;for(const uploaded of all.filter(v=>v.label.startsWith('upload-'))){assert(uploaded.response.id);path=path.replaceAll(uploaded.response.id,'<'+uploaded.label+'>');}return{method:row.method,path,status:row.status,bytes:row.bytes,sha256:row.sha256,headers:row.headers,response:row.response};}
const left=records(reference),right=records(candidate),selected=left.filter(v=>v.path.startsWith('/api/assets/')||v.path.startsWith('/api/download/archive'));assert(selected.length>=50);assert.equal(right.filter(v=>v.path.startsWith('/api/assets/')||v.path.startsWith('/api/download/archive')).length,selected.length);
for(const row of selected){const other=right.find(v=>v.label===row.label);assert(other,row.label);assert.deepEqual(normalized(other,right),normalized(row,left),row.label);}
const zipLeft=reference.checks.filter(v=>v.exactOriginalBytes),zipRight=candidate.checks.filter(v=>v.exactOriginalBytes);assert.deepEqual(zipRight,zipLeft);assert.equal(zipLeft.length,16);
for(const summary of[reference,candidate]){assert.deepEqual(summary.cleanup,{remainingUsers:0,remainingAssets:0,remainingCapturedOriginals:0});assert.equal(summary.checks.filter(v=>v.format).length,3);}
console.log(JSON.stringify({referenceRun:reference.runID,candidateRun:candidate.runID,selectedHTTPResponses:selected.length,exactMediaAndSelectedHeaders:true,exactErrorBodies:true,ZIPArchivesEach:zipLeft.length,ZIPEntriesEach:zipLeft.reduce((n,v)=>n+v.entries,0),formats:['JPEG','PNG','HEIC'],normalization:['Owned uploaded asset IDs only','Share keys redacted in original records; credentials never compared'],uncompared:['Fresh temporary-file Last-Modified/ETag and ZIP container timestamps','Unlisted structural/permission/concurrency/fault variants'],sourceEvidence:reference.evidence,candidateEvidence:candidate.evidence},null,2));
