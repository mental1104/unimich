/** 比较原版和 Go 的已有头像文件协议；原文件只接受独立生成/解码/磁盘哈希核验过的夹具，不能证明上传已实现。 */
import assert from 'node:assert/strict';import{readFileSync,writeFileSync}from'node:fs';import{resolve}from'node:path';
const [leftDirectory,rightDirectory]=process.argv.slice(2);for(const path of[leftDirectory,rightDirectory])assert(path?.startsWith('/'),'Absolute evidence paths required');
/** read 只读取 directory 下 file 的脱敏 JSON 收据，不读取凭据。 */
const read=(directory,file)=>JSON.parse(readFileSync(resolve(directory,file),'utf8'));
const left=read(leftDirectory,'http.json'),right=read(rightDirectory,'http.json'),summaries=[leftDirectory,rightDirectory].map(d=>read(d,'summary.json')),files=[leftDirectory,rightDirectory].map(d=>read(d,'files.json'));
for(const s of summaries){assert(s.assertionsPassed);assert.equal(s.cleanup.remainingUsers,0);assert.equal(s.cleanup.remainingAssets,0);assert.equal(s.cleanup.remainingCapturedImageFiles,0);}
for(const evidence of files){const generated=evidence.filter(x=>x.verified);assert.equal(generated.length,4);assert.equal(generated.filter(x=>x.metadata?.format==='jpeg').length,3);assert.equal(evidence.filter(x=>x.removedByOriginalWorker).length,3);}
const results=[];
for(const row of left.filter(x=>x.label.startsWith('image-'))){const other=right.find(x=>x.label===row.label);assert(other,'Missing profile response '+row.label);assert.equal(other.status,row.status,row.label);assert.deepEqual(other.response,row.response,row.label+' JSON');for(const key of['headers','bytes','sha256'])assert.deepEqual(other[key],row[key],row.label+' '+key);results.push({label:row.label,result:'passed'});}
const generated=files.map(rows=>rows.filter(x=>x.verified));for(let i=0;i<generated[0].length;i++)for(const key of['size','sha256','etag','modified','metadata'])assert.deepEqual(generated[1][i][key],generated[0][i][key],'Independent fixture '+key);
const summary={kind:'existing_profile_image_http_comparison',passed:true,compared:results.length,actualDecodedJPEGsEach:3,emptyFilesEach:1,actualWorkerDeletionsEach:3,normalization:'None for selected protocol headers/bytes/hashes/JSON; deterministic synthetic files with 1970 mtime verified independently',uploadAcceptance:false,results};writeFileSync(resolve(rightDirectory,'comparison.json'),JSON.stringify(summary,null,2));console.log(JSON.stringify(summary));
