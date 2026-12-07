/** 比较已达到明确阶段的面孔/人物响应和独立 JPEG 收据；不把异步初始快照当成缩略图终态。 */
import assert from 'node:assert/strict';
import {readFileSync,writeFileSync,existsSync} from 'node:fs';
import {resolve} from 'node:path';

const [referenceDirectory,candidateDirectory]=process.argv.slice(2);
assert(referenceDirectory?.startsWith('/')&&candidateDirectory?.startsWith('/'),'Absolute private evidence directories required');
/** read 从 directory 读取指定 file 的 JSON，不访问测试栈或输出凭据。 */
const read=(directory,file)=>JSON.parse(readFileSync(resolve(directory,file),'utf8'));
const reference=read(referenceDirectory,'http.json'),candidate=read(candidateDirectory,'http.json');
const symbols=new Map();
const cityProof=[referenceDirectory,candidateDirectory].map(dir=>existsSync(resolve(dir,'cities-proof.json'))?read(dir,'cities-proof.json'):[]);

for(const row of reference.filter(row=>row.response?.id&&/^(user-create-|person-create-|upload-|key-create-|batch-(source|target)-create|batch-key-create|discovery-key-create-)/.test(row.label))){
 const other=candidate.find(x=>x.label===row.label);assert(other,'Missing creation receipt: '+row.label);symbols.set(row.response.id,row.label);symbols.set(other.response.id,row.label);
}

// 探索页新增标签的身份必须由真实创建收据绑定，不能把任意响应 UUID 统一替换。
for(const row of reference.filter(row=>row.response?.id&&/^explore-(tag-create|key-create-)/.test(row.label))){const other=candidate.find(x=>x.label===row.label);assert(other,'Missing explore creation receipt');symbols.set(row.response.id,row.label);symbols.set(other.response.id,row.label);}

/** normalize 仅替换收据绑定的身份/派生路径及服务器时间；保留框坐标、人物归属、列表顺序及空值。
 * value 是脱敏 HTTP 响应，key 用于识别原响应的时间/缩略图字段，不能用于任意用户数据。
 */
function normalize(value,key=''){
 if(['createdAt','updatedAt','profileChangedAt'].includes(key))return '<server-generated-time>';
 if(key==='thumbnailPath'&&value){const personID=value.split('/').at(-1).replace(/\.jpeg$/,'');assert(symbols.has(personID),'Unbound thumbnail identity');return 'thumbnail:'+symbols.get(personID);}
 if(Array.isArray(value))return value.map(item=>normalize(item));
 if(value&&typeof value==='object')return Object.fromEntries(Object.entries(value).map(([key,item])=>[key,key==='value'&&typeof value.data?.createdAt==='string'&&item===value.data.createdAt?'<server-generated-time>':normalize(item,key)]));
 if(typeof value==='string'){if(key==='originalPath'){const proof=cityProof.flat().find(p=>p.originalPath===value);assert(proof?.verified&&symbols.has(proof.id),'Unverified original path');return 'original:'+symbols.get(proof.id);}if(key==='checksum'){const proof=cityProof.flat().find(p=>p.checksum===value);assert(proof?.verified&&Buffer.from(proof.sha1,'hex').toString('base64')===value,'Unverified checksum');return '<verified-owned-original-checksum>';}for(const dir of[referenceDirectory,candidateDirectory])value=value.split(dir.split('/').at(-1)).join('<test-run>');return symbols.get(value)??value;}
 return value;
}

// 面孔由公开 GET 返回；用实际框和人物语义对应身份，不按数组位置或任意 UUID 自动对齐。
for(const row of reference.filter(row=>Array.isArray(row.response)&&row.response.some(x=>x&&typeof x==='object'&&'boundingBoxX1'in x))){
 const other=candidate.find(x=>x.label===row.label);assert(other,'Missing face response: '+row.label);
 for(const face of row.response){if(symbols.has(face.id))continue;const match=other.response.find(f=>f.boundingBoxX1===face.boundingBoxX1&&f.boundingBoxX2===face.boundingBoxX2&&f.boundingBoxY1===face.boundingBoxY1&&f.boundingBoxY2===face.boundingBoxY2&&symbols.get(f.person?.id)===symbols.get(face.person?.id));assert(match,'Cannot bind face receipt');const symbol='face-'+symbols.size;symbols.set(face.id,symbol);symbols.set(match.id,symbol);}
}
const selected=/^(faces-initial|face-query-uppercase-resource|statistics-|people-|album-shared-faces|foreign-|cross-owner-|locked-cannot-|reassigned-face-person|face-before-asset-lock|locked-asset-|soft-delete-hidden|soft-deleted-reassign-source-error|force-again-denied|uppercase-face-delete|deleted-person-face-retained|anonymous-face-|city-|discovery-(?!key-create)|batch-(anonymous|empty|invalid-|foreign-preflight|target-before|move-and-duplicate|unmatched-still-result|key-empty))/;
const results=[];
// 统计的伙伴创建/更新属于夹具准备，按邮箱派生的头像随运行身份变化；其效果通过后续真实计数核验。
// 原探索最近上传的详情回读没有 ORDER BY；仅两个明确多项用例按已绑定资产身份比较集合，选择范围另由独立 SQL 核验。

for(const row of reference.filter(row=>(selected.test(row.label)||/^sample-(?!partner-create|partner-enable)/.test(row.label)||/^count-(?!key-create|partner-create|partner-timeline)/.test(row.label)||/^explore-(?!key-create|tag-create|tag-attach)/.test(row.label))&&row.label!=='city-duplicate-choice'&&row.label!=='sample-random-limit-choice')){const other=candidate.find(x=>x.label===row.label);assert(other,'Missing response: '+row.label);assert.equal(other.status,row.status,row.label);let left=normalize(other.response),right=normalize(row.response);if(['explore-recent-limit','explore-key-asset.read'].includes(row.label)){for(const groups of[left,right])for(const group of groups)group.items.sort((a,b)=>a.data.id.localeCompare(b.data.id));}if(Array.isArray(left)&&/^sample-random-/.test(row.label)){for(const rows of[left,right])rows.sort((a,b)=>a.id.localeCompare(b.id));}if(/^sample-large-/.test(row.label)&&Array.isArray(left)){for(const rows of[left,right])rows.sort((a,b)=>(b.exifInfo.fileSizeInByte-a.exifInfo.fileSizeInByte)||a.id.localeCompare(b.id));}assert.deepEqual(left,right,row.label);results.push({label:row.label,result:'passed'});}
// 同城的候选顺序原本未指定；各端必须返回一项、身份已绑定且原片字节已独立核验。
const duplicateRecords=[reference,candidate].map(rows=>rows.find(r=>r.label==='city-duplicate-choice'));
const cityDuplicateRepresentativeVerifiedSeparately=duplicateRecords.every(Boolean);
if(duplicateRecords.some(Boolean)){assert(cityDuplicateRepresentativeVerifiedSeparately);for(const [index,record]of duplicateRecords.entries()){assert.equal(record.response.length,1);assert(symbols.has(record.response[0].id));assert(cityProof[index].some(p=>p.id===record.response[0].id&&p.verified));}}

// 原随机抽样不承诺跨数据库相同 UUID；单项必须匹配同端完整候选投影，并有独立原片收据。
const randomChoices=[reference,candidate].map(rows=>rows.find(r=>r.label==='sample-random-limit-choice'));
const randomChoiceVerifiedSeparately=randomChoices.every(Boolean);
if(randomChoices.some(Boolean)){assert(randomChoiceVerifiedSeparately);for(const [index,choice]of randomChoices.entries()){assert.equal(choice.response.length,1);const row=choice.response[0],all=[reference,candidate][index].find(r=>r.label==='sample-random-all-two').response;assert.deepEqual(row,all.find(x=>x.id===row.id));assert(symbols.has(row.id));assert(cityProof[index].some(p=>p.id===row.id&&p.verified));}}

const left=read(referenceDirectory,'thumbnails.json'),right=read(candidateDirectory,'thumbnails.json');assert.equal(left.length,right.length);
for(const file of left){const other=right.find(f=>f.stage===file.stage&&symbols.get(f.personID)===symbols.get(file.personID));assert(other,'Missing thumbnail receipt');for(const field of ['format','width','height','hash'])assert.equal(other[field],file[field],'Thumbnail '+field);}
const summary={kind:'selected_faces_response_comparison',compared:results.length,jpegFiles:left.length,passed:true,cityDuplicateRepresentativeVerifiedSeparately,randomChoiceVerifiedSeparately,normalization:'Receipt-bound IDs/owned original paths, independently verified fixture checksums, run names and timestamps; two explicit unordered explore recent lists compared by receipt-bound identity after independent top-12 membership checks; random multi-item lists compared as sets and equal file-size ties by identity; initial async face snapshots and unselected legacy validation/403 details not claimed',results};writeFileSync(resolve(candidateDirectory,'comparison.json'),JSON.stringify(summary,null,2));console.log(JSON.stringify(summary));
