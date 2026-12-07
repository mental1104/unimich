/** 独立核验3类实例相关信息；原始HTTP差异继续保留，只在完整旁证成立后生成环境归一化视图。 */
import fs from 'node:fs';
import path from 'node:path';
import assert from 'node:assert/strict';
import {createHash} from 'node:crypto';
import {execFileSync,spawnSync} from 'node:child_process';

const metadataNames={build:'IMMICH_BUILD',buildUrl:'IMMICH_BUILD_URL',buildImage:'IMMICH_BUILD_IMAGE',buildImageUrl:'IMMICH_BUILD_IMAGE_URL',repository:'IMMICH_REPOSITORY',repositoryUrl:'IMMICH_REPOSITORY_URL',sourceRef:'IMMICH_SOURCE_REF',sourceCommit:'IMMICH_SOURCE_COMMIT',sourceUrl:'IMMICH_SOURCE_URL',thirdPartySourceUrl:'IMMICH_THIRD_PARTY_SOURCE_URL',thirdPartyBugFeatureUrl:'IMMICH_THIRD_PARTY_BUG_FEATURE_URL',thirdPartyDocumentationUrl:'IMMICH_THIRD_PARTY_DOCUMENTATION_URL',thirdPartySupportUrl:'IMMICH_THIRD_PARTY_SUPPORT_URL'};

/** observeBuild 在已核验所属api容器上读取公共构建资料；out只保存指定工具文件，环境仅提取公开白名单字段。 */
export function observeBuild(api,out){
 const metadata={};for(const[key,name]of Object.entries(metadataNames)){const value=api.Config.Env.find(v=>v.startsWith(name+'='));if(value!==undefined)metadata[key]=value.slice(name.length+1);}
 let versions,files=[];
 if(api.Config.Entrypoint?.includes('/immich-api')){
  const folder=path.join(out,'runtime-public-components');fs.mkdirSync(folder,{mode:0o700});
  execFileSync('docker',['cp',api.Id+':/build/tool-versions.json',folder+'/manifest.json']);
  const manifest=JSON.parse(fs.readFileSync(folder+'/manifest.json'));assert.deepEqual(Object.keys(manifest).sort(),['exiftool','ffmpeg','imagemagick','libvips']);versions={nodejs:''};
  for(const[name,entry]of Object.entries(manifest)){
   assert(entry.file.startsWith('/usr/')&&!entry.file.includes('..')&&/^[a-f0-9]{64}$/.test(entry.sha256)&&typeof entry.version==='string'&&entry.version);
   const destination=folder+'/'+name;execFileSync('docker',['cp','-L',api.Id+':'+entry.file,destination]);
   const digest=createHash('sha256').update(fs.readFileSync(destination)).digest('hex');assert.equal(digest,entry.sha256,'Running component differs from build provenance: '+name);versions[name]=entry.version;files.push({name,file:entry.file,sha256:digest});
  }
  const node=spawnSync('docker',['exec',api.Id,'/usr/bin/node','--version'],{encoding:'utf8'});assert.notEqual(node.status,0);assert(/no such file|not found/i.test(node.stdout+node.stderr),'Node absence not independently established');
 }else{
  const program=String.raw`const fs=require('fs'),cp=require('child_process'),crypto=require('crypto'),path=require('path');const lock=JSON.parse(fs.readFileSync('/build/build-lock.json')),entries=[...(lock.sources||[]),...(lock.packages||[])],vendor=require('module').createRequire(require.resolve('exiftool-vendored')),exif=path.join(path.dirname(vendor.resolve('exiftool-vendored.pl/package.json')),'bin/exiftool'),files={ffmpeg:'/usr/lib/jellyfin-ffmpeg/ffmpeg',libvips:'/usr/local/lib/libvips.so.42',imagemagick:'/usr/local/lib/libMagickCore-7.Q16HDRI.so.10',exiftool:exif},versions={nodejs:process.version},observations=[];for(const[name,file]of Object.entries(files)){versions[name]=name==='exiftool'?cp.execFileSync('/usr/bin/perl',[file,'-ver'],{encoding:'utf8'}).trim():entries.find(v=>v.name===name).version;observations.push({name,file,sha256:crypto.createHash('sha256').update(fs.readFileSync(file)).digest('hex')});}console.log(JSON.stringify({versions,files:observations}));`;
  const reference=JSON.parse(execFileSync('docker',['exec','-w','/usr/src/app/server',api.Id,'node','-e',program],{encoding:'utf8',timeout:15000}));versions=reference.versions;files=reference.files;
 }
 return{apiImage:api.Image,metadata,versions,files};
}

/** sampleDisk 在所属worker共享的library上只读statfs，返回独立字节量和块大小；不依赖API结果推算样本。 */
export function sampleDisk(worker){
 const program="const s=require('fs').statfsSync('/data/library');console.log(JSON.stringify({available:s.bavail*s.bsize,free:s.bfree*s.bsize,total:s.blocks*s.bsize,blockSize:s.bsize}));";
 return JSON.parse(execFileSync('docker',['exec',worker.Id,'node','-e',program],{encoding:'utf8'}));
}

/** humanSize 以协议规定的1024单位及一位小数表达value，用于核对API内部原始量与展示量一致，不替代独立statfs。 */
function humanSize(value){const units=['B','KiB','MiB','GiB','TiB','PiB','EiB'];let unit=0;while(value>=1024&&unit<units.length-1){value/=1024;unit++;}return(unit?value.toFixed(1):String(value))+' '+units[unit];}

/** canonicalInformation 逐项核对row与observations的SQL/镜像/磁盘旁证，再归一化确定属于实例的字段；未知字段仍参与对照。 */
export function canonicalInformation(row,observations){
 const result=structuredClone(row);if(!observations||row.status!==200)return result;
 if(row.path==='/api/plugins'&&row.method==='GET'){
  assert(Array.isArray(result.response));for(const plugin of result.response){const stored=observations.plugins.find(v=>v.id===plugin.id);assert(stored,'Plugin not independently present');assert.equal(plugin.name,stored.name);assert.equal(plugin.createdAt,new Date(stored.createdAt).toISOString());assert.equal(plugin.updatedAt,new Date(stored.updatedAt).toISOString());plugin.id='<plugin:'+stored.name+'>';plugin.createdAt='<plugin-createdAt>';plugin.updatedAt='<plugin-updatedAt>';}
 }else if(row.path==='/api/server/about'&&row.method==='GET'){
  const value=result.response,{metadata,versions}=observations.build;
  for(const key of Object.keys(metadataNames)){assert.equal(Object.hasOwn(value,key),Object.hasOwn(metadata,key),'Build metadata presence differs: '+key);if(Object.hasOwn(metadata,key))assert.equal(value[key],metadata[key],'Build metadata differs: '+key);delete value[key];}
  value.buildMetadata='<independently-verified-container-metadata>';
  for(const[key,version]of Object.entries(versions)){assert.equal(value[key],version,'Runtime/tool version differs: '+key);value[key]='<independently-verified-'+key+'>';}
 }else if(row.path==='/api/server/storage'&&row.method==='GET'){
  const value=result.response,observation=observations.disk[row.operationId];assert(observation,'Missing disk observation');const {before,after}=observation;
  assert.equal(before.total,after.total);assert.equal(value.diskSizeRaw,before.total);
  assert(value.diskAvailableRaw>=Math.min(before.available,after.available)&&value.diskAvailableRaw<=Math.max(before.available,after.available),'Available bytes outside independent bracket');
  const free=value.diskSizeRaw-value.diskUseRaw;assert(free>=Math.min(before.free,after.free)&&free<=Math.max(before.free,after.free),'Free bytes outside independent bracket');
  assert(value.diskAvailableRaw<=free&&free<=value.diskSizeRaw);assert.equal(value.diskAvailableRaw%before.blockSize,0);assert.equal(free%before.blockSize,0);
  assert.equal(value.diskUsagePercentage,Number((value.diskUseRaw/value.diskSizeRaw*100).toFixed(2)));
  for(const[key,raw]of [['diskAvailable','diskAvailableRaw'],['diskSize','diskSizeRaw'],['diskUse','diskUseRaw']])assert.equal(value[key],humanSize(value[raw]));
  for(const key of ['diskAvailable','diskSize','diskUse','diskAvailableRaw','diskSizeRaw','diskUseRaw','diskUsagePercentage'])value[key]='<independently-verified-'+key+'>';
 }
 return result;
}
