/** 对照首次管理员注册完整响应、Cookie与持久化状态；受控竞争逐结果比较，8请求突发保留两种合法竞争时序。 */
import fs from 'node:fs';import assert from 'node:assert/strict';
const [sourcePath,candidatePath]=process.argv.slice(2);assert(sourcePath?.startsWith('/')&&candidatePath?.startsWith('/'));
/** load 验证回执完成、精确清理和零账号边界，只从实际SQL夹具建立随机身份/时间映射。 */
function load(file){const summary=JSON.parse(fs.readFileSync(file));assert(summary.assertionsPassed&&summary.executionCompleted&&!summary.fatal);assert.equal(summary.requests,40);assert.equal(summary.concurrency.controlledParticipants,3);assert.equal(summary.concurrency.blockedWrites,3);assert.equal(summary.concurrency.burstParticipants,8);assert(summary.cleanup.composeBytesRestored&&summary.cleanup.usersRemaining===0);const boundary=JSON.parse(fs.readFileSync(summary.evidence+'/boundary.json'));assert.equal(boundary.initialUsers,0);const records=JSON.parse(fs.readFileSync(summary.evidence+'/http.json')),fixtures=JSON.parse(fs.readFileSync(summary.evidence+'/fixtures.json')),aliases=new Map();
 for(const user of fixtures){assert.equal(user.isAdmin,true);assert.equal(user.storageLabel,'admin');assert.equal(user.shouldChangePassword,true);assert.equal(user.quotaSizeInBytes,null);aliases.set(user.id,'<user:'+user.case+'>');aliases.set(user.clusterGroupId,'<group:'+user.case+'>');aliases.set(user.email,'<email:'+user.case+'>');}
 const start=Number(summary.runID.split('-')[1]),end=fs.statSync(summary.evidence+'/summary.json').mtimeMs;
 /** cookies 保留Cookie值/属性，属性顺序不构成协议差异；400日期有效期需先落在真实执行时窗内。 */
 function cookies(values){return values.map(text=>{const parts=text.split(';').map(v=>v.trim()),value=parts.shift(),attributes={};for(const part of parts){const index=part.indexOf('=');attributes[(index<0?part:part.slice(0,index)).toLowerCase()]=index<0?true:part.slice(index+1);}assert.equal(attributes['max-age'],'34560000');const expires=Date.parse(attributes.expires);assert(expires>=start+400*86400000-1000&&expires<=end+400*86400000+1000,'Cookie expiry outside execution window');attributes.expires='<validated-400-day-expiry>';if(attributes.samesite)attributes.samesite=attributes.samesite.toLowerCase();return{value,attributes};});}
 /** normalize 验证response中的实际用户字段与该次SQL快照相符，其他字段、null、数组与错误正文原样保留。 */
 function normalize(value,record,key=''){
  if(Array.isArray(value))return value.map(v=>normalize(v,record,key));
  if(value&&typeof value==='object'){const stored=record.users.find(v=>v.id===value.id);return Object.fromEntries(Object.entries(value).map(([name,v])=>{
   if(stored&&['createdAt','updatedAt','profileChangedAt'].includes(name)){assert.equal(v,new Date(stored[name]).toISOString(),'User timestamp differs from SQL');return[name,'<SQL-'+name+'>'];}
   if(stored&&name==='avatarColor'){let expected=stored.avatarColor;if(expected===null){const colors=['primary','pink','red','yellow','blue','green','purple','orange','gray','amber'];expected=colors[Array.from(stored.email).reduce((sum,c)=>sum+c.codePointAt(0),0)%10];}assert.equal(v,expected,'Avatar differs from SQL/email derivation');return[name,'<SQL-or-email-avatar>'];}
   return[name,normalize(v,record,name)];
  }));}
  if(typeof value!=='string')return value;if(aliases.has(value))return aliases.get(value);return value.replaceAll(summary.runID,'<run>');
 }
 const normalized=records.map(r=>({label:r.label,method:r.method,path:r.path,status:r.status,headers:r.headers,cookies:cookies(r.cookies),response:normalize(r.response,r)}));
 return{summary,records:normalized,fixtures:fixtures.map(v=>({case:v.case,passwordState:v.passwordState,isAdmin:v.isAdmin,storageLabel:v.storageLabel,quotaSizeInBytes:v.quotaSizeInBytes,shouldChangePassword:v.shouldChangePassword}))};
}
const source=load(sourcePath),candidate=load(candidatePath),differences=[];
/** compare 保存完整不一致项而非只返回成功数，名称用于定位场景或竞争分布。 */
function compare(name,left,right){try{assert.deepEqual(right,left);}catch{differences.push({name,source:left,candidate:right});}}
const indexed=/^(race-[0-2]|burst-[0-7])$/;
for(const left of source.records.filter(v=>!indexed.test(v.label))){const right=candidate.records.find(v=>v.label===left.label);compare(left.label,left,right);}
/** controlled 将所有已通过setup门禁的3个写入按状态比较，赢家身份已由实际SQL归属归一化。 */
function controlled(rows){const result=rows.filter(v=>/^race-[0-2]$/.test(v.label)).map(v=>({...v,label:'controlled-race-result'})).sort((a,b)=>a.status-b.status);assert.equal(result.length,3);return result;}
compare('controlled-race',controlled(source.records),controlled(candidate.records));
const guard=source.records.find(v=>v.label==='minimal-duplicate-empty'),conflict=source.records.find(v=>/^race-[0-2]$/.test(v.label)&&v.status===500);assert(guard?.status===400&&conflict);
/** burst 验证唯一赢家和每份失败的原始正文/头/Cookie；晚到400与已过门禁500按真实并发时序均合法，分布另保留。 */
function burst(rows){const result=rows.filter(v=>/^burst-[0-7]$/.test(v.label));assert.equal(result.length,8);const winners=result.filter(v=>v.status===201);assert.equal(winners.length,1);for(const row of result.filter(v=>v.status!==201)){const expected=row.status===400?guard:conflict;assert([400,500].includes(row.status));assert.deepEqual({...row,label:'race-failure'},{...expected,label:'race-failure'},'Burst failed response differs from original guard/conflict contract');}return{winner:{...winners[0],label:'burst-winner'},failedRequests:7};}
compare('eight-request-burst',burst(source.records),burst(candidate.records));compare('stored-registration-state',source.fixtures,candidate.fixtures);
/** statusCounts 保留突发的实际400/500分布，不把合法时序差异从原始结果里抹去。 */
function statusCounts(rows){const result={};for(const row of rows.filter(v=>/^burst-[0-7]$/.test(v.label)))result[row.status]=(result[row.status]??0)+1;return result;}
const proof={sourceRunID:source.summary.runID,candidateRunID:candidate.summary.runID,requestsEach:40,fullResponsesCompared:40,sourceImage:source.summary.apiImage,candidateImage:candidate.summary.apiImage,controlledParticipantsEach:3,burstParticipantsEach:8,sourceBurstStatusCounts:statusCounts(source.records),candidateBurstStatusCounts:statusCounts(candidate.records),cookieContractVerified:true,persistedPasswordStateCompared:true,normalization:['Only actual SQL fixture identities and timestamps','Avatar value verified from SQL or exact synthetic email','Cookie attributes retain values; expiry independently validated against execution window','Controlled 3-way race sorted by status; natural burst accepts only original verified guard/conflict envelopes and exactly one winner'],differences,passed:differences.length===0};console.log(JSON.stringify(proof,null,2));if(!proof.passed)process.exitCode=1;
