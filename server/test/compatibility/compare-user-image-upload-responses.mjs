/** 比较真实上传的错误正文与独立验证后的图像结果；动态用户、路径、时间由各自 HTTP 客户端严格验证。 */
import assert from 'node:assert/strict';
import {readFileSync} from 'node:fs';
import {resolve} from 'node:path';

const directories=process.argv.slice(2);
assert.equal(directories.length,2,'Two absolute evidence directories required');
for(const directory of directories)assert(directory.startsWith('/'));
/** read 读取 directory 中的脱敏 file 收据；不访问会话或密钥。 */
function read(directory,file){return JSON.parse(readFileSync(resolve(directory,file),'utf8'));}
const [left,right]=directories.map(d=>({summary:read(d,'summary.json'),http:read(d,'http.json'),files:read(d,'files.json')}));
for(const result of [left,right]){
 assert(result.summary.assertionsPassed);
 assert(Object.values(result.summary.cleanup).every(n=>n===0));
 assert.equal(result.summary.imagesIndependentlyVerified,5);
 assert.equal(result.files.length,5);
}
const selected=left.http.filter(row=>row.label.startsWith('upload-'));
for(const row of selected){
 const other=right.http.find(candidate=>candidate.label===row.label);assert(other,row.label);
 assert.equal(other.status,row.status,row.label);
 if(row.status!==201){assert.deepEqual(other.response,row.response,row.label);continue;}
 const proofs=[left,right].map(result=>result.files.find(file=>file.label===row.label));
 for(let i=0;i<proofs.length;i++){
  const proof=proofs[i],body=i?other.response:row.response;
  assert(proof?.verified,row.label);assert.equal(body.userId,proof.userID);assert.equal(body.profileImagePath,proof.path);
  assert(Number.isFinite(Date.parse(body.profileChangedAt)));
 }
 for(const key of ['sha256','size','format','width','height','icc'])assert.deepEqual(proofs[0][key],proofs[1][key],row.label+' '+key);
}
console.log(JSON.stringify({kind:'profile_image_upload_http_comparison',passed:true,compared:selected.length,verifiedImageOutputsEach:5,dynamicFields:'User/path/time independently checked by each HTTP client and linked to disk proofs; all selected errors and encoded image hashes compared exactly'}));
