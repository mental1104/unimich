/** 从只读捕获的原SyncRepository SELECT生成固定sqlc输入；不生成运行时SQL拼接、不执行迁移。 */
import fs from'node:fs';import assert from'node:assert/strict';import{resolve,dirname}from'node:path';import{fileURLToPath}from'node:url';
const reference=JSON.parse(fs.readFileSync(process.argv[2])),root=resolve(dirname(fileURLToPath(import.meta.url)),'..');assert.equal(reference.kind,'original_sync_query_reference');const existing=new Set(['asset','assetExif','authUser','user']);
/** upper 保留源实体方法名，只提升第一个字符；value必须是固定字段/方法名，返回sqlc标识的一段。 */
function upper(value){assert.match(value,/^[A-Za-z][A-Za-z0-9]*$/);return value[0].toUpperCase()+value.slice(1);}
const parameterNames={userId:'user_id',nowId:'now_id',afterId:'after_id',originId:'origin_id',beforeId:'before_id'},manifest=[];let sql='-- Code generated from frozen original SyncRepository SELECT references. DO NOT EDIT.\n-- 仅供sqlc分析/原生只读查询，不是数据库迁移。\n\n';
for(const item of reference.queries.filter(v=>!existing.has(v.field))){
 const prefix='SyncRead'+upper(item.field)+upper(item.method),key=item.field+'.'+item.method,parameters=[];let text=item.sql;
 text=text.replace(/\$(\d+)\b/g,(_,number)=>{const value=item.parameters[Number(number)-1],sentinel=Object.keys(reference.sentinels).find(k=>reference.sentinels[k]===value);if(sentinel){const name=parameterNames[sentinel];assert(name);if(!parameters.includes(name))parameters.push(name);return"sqlc.arg('"+name+"')::uuid";}if(value===null)return'NULL';if(typeof value==='boolean')return value?'true':'false';if(typeof value==='number'){assert(Number.isFinite(value));return String(value);}assert.equal(typeof value,'string');return"'"+value.replaceAll("'","''")+"'";});
 // 内部白平衡结果只在照片详情按 EXIF 权限返回。分页前过滤，避免历史补提触发全库移动端同步。
 if(item.field==='assetMetadata'){
  const table=item.method==='getDeletes'?'asset_metadata_audit':'asset_metadata';
  assert(text.includes(' where '));
  text=text.replace(' where ',` where "${table}"."key" <> 'fork.white-balance' and `);
 }
 const cursor=item.method==='getCreatedAfter'?'createId':item.method==='getAlbumUsers'?null:item.method.startsWith('getDeletes')?'id':'updateId';assert(cursor===null||item.columns.some(v=>v.name===cursor));const paged=cursor!==null&&item.method!=='getCreatedAfter';
 // 同一资产可经多个相簿重复出现。隐藏关联ID只用于服务内下一页，客户端ACK仍沿用原单一updateId。
 const tieCursor=item.method==='getUpdates'&&['albumAsset','albumAssetExif'].includes(item.field)?'_syncAlbumId':null;
 const columns=[...item.columns];if(tieCursor){const index=text.indexOf(' from ');assert(index>0);text=text.slice(0,index)+', "album_asset"."albumId" as "_syncAlbumId"'+text.slice(index);assert(text.endsWith('"updateId" asc'));text+=', "album_asset"."albumId" asc';columns.push({name:tieCursor,oid:2950});}
 const native=text+(paged?' LIMIT 256':'');const name=prefix+(item.after?'After':'All');sql+='-- name: '+name+' :many\n'+native+';\n\n';manifest.push({...item,name,key,parameters,columns,cursor,paged,tieCursor,resume:false,keepCursorInPayload:item.field==='assetOcr'&&item.method==='getDeletes'});
 if(tieCursor&&item.after){
  // Resume只在服务已消费一页后使用；初始After查询仍严格大于客户端ACK，避免重放同一资产的关联。
  const owner=item.field==='albumAsset'?'asset':'asset_exif',predicate='"'+owner+'"."updateId" > sqlc.arg(\'after_id\')::uuid';assert(native.includes(predicate));const resume=native.replace(predicate,'("'+owner+'"."updateId", "album_asset"."albumId") > (sqlc.arg(\'after_id\')::uuid, sqlc.arg(\'after_tie_id\')::uuid)');const resumeName=prefix+'Resume';sql+='-- name: '+resumeName+' :many\n'+resume+';\n\n';manifest.push({...item,name:resumeName,key,parameters:[...parameters,'after_tie_id'],columns,cursor,paged,tieCursor,resume:true,keepCursorInPayload:false});
 }
}
fs.writeFileSync(root+'/db/queries/sync_extended.sql',sql);fs.writeFileSync(root+'/tools/sync-query-reference.json',JSON.stringify({kind:'native_sync_query_generation_reference',workerImage:reference.workerImage,sourceHashes:reference.workingSourceHashes,queries:manifest},null,2)+'\n');console.log(JSON.stringify({queries:manifest.length,fields:[...new Set(manifest.map(v=>v.field))],output:'db/queries/sync_extended.sql'}));
