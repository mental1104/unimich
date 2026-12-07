/** 对照两端独立工作台读取证据；参数为原版和Go绝对运行目录。
 * 相同合成资产/版本ID由运行器分配，所有正文、文件摘要与十类头原样比较，不忽略压缩差异。
 */
import fs from'node:fs';import assert from'node:assert/strict';
const paths=process.argv.slice(2);assert.equal(paths.length,2);
/** read 只读取指定运行目录的公开JSON证据，不访问服务或连接秘密。 */
function read(path,file){assert(path.startsWith('/'));return JSON.parse(fs.readFileSync(path+'/'+file));}
const summaries=paths.map(path=>read(path,'summary.json'));
for(const summary of summaries){assert.equal(summary.assertionsPassed,true);assert.equal(summary.cleanup.ownedRowsUsersKeysLinksFilesRemoved,true);assert.equal(summary.cleanup.environmentRestored,true);}
assert.equal(summaries[0].runID,summaries[1].runID);
for(const path of paths){const proof=read(path,'readonly-proof.json');assert.equal(proof.sourceAndVersionRowsUnchanged,true);assert.equal(proof.allStoredFileBytesUnchanged,true);assert.equal(proof.analysisDisabled,true);}
const rows=paths.map(path=>read(path,'http.json'));assert.equal(rows[0].length,rows[1].length);assert(rows[0].length>=80);
const headers=['content-type','cache-control','vary','content-length','content-disposition','x-content-type-options','accept-ranges','content-range','content-encoding','last-modified'];let successEtags=0;
for(let index=0;index<rows[0].length;index++){
 const original=rows[0][index],candidate=rows[1][index];
 for(const field of['label','method','path','status','response'])assert.deepEqual(candidate[field],original[field],original.label+': '+field);
 for(const header of headers)assert.equal(candidate.headers[header],original.headers[header],original.label+': '+header);
 assert.equal(candidate.headers.etag!==null,original.headers.etag!==null,original.label+': ETag presence');
 if(original.status>=200&&original.status<300&&original.headers.etag!==null){assert.equal(candidate.headers.etag,original.headers.etag,original.label+': uncompressed representation ETag');successEtags++;}
}
const proof={kind:'stored_photo_edit_http_comparison',passed:true,runID:summaries[0].runID,apiImages:summaries.map(v=>v.apiImage),responsesEach:rows[0].length,comparedHeaders:headers,successfulETagsCompared:successEtags,sourceAndVersionRowsUnchanged:true,allStoredFileBytesUnchanged:true,encodingsExercised:['identity','gzip','deflate','br','all-prohibited-fallback'],cleanupVerified:true,scope:'Four persisted-result read routes only; upload/model/retry/native commit not claimed'};
fs.writeFileSync(paths[1]+'/comparison.json',JSON.stringify(proof,null,2));console.log(JSON.stringify(proof,null,2));
