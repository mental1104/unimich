/** 用反例验证旁证校验不能静默擦掉错误；真实容器/SQL/磁盘来源由实际HTTP矩阵收集。 */
import test from 'node:test';
import assert from 'node:assert/strict';
import {canonicalInformation} from './runtime-information-observations.mjs';

// 插件只允许已存在记录的随机身份和持久化时间不同；未知字段继续传给严格比较器。
test('plugin timestamps and identity require exact SQL evidence',()=>{
 const plugin={id:'plugin-fixture',name:'native-core',createdAt:'1970-01-01T00:00:00.000Z',updatedAt:'1970-01-01T00:00:01.000Z',extra:'retained'};
 const row={method:'GET',path:'/api/plugins',status:200,response:[plugin]},observations={plugins:[plugin]};
 assert.equal(canonicalInformation(row,observations).response[0].extra,'retained');
 for(const field of ['id','name','createdAt','updatedAt']){const bad=structuredClone(row);bad.response[0][field]='wrong';assert.throws(()=>canonicalInformation(bad,observations));}
});

// 构建字段的存在性、实际值及工具版本都要匹配旁证，业务版本和未知响应字段不归一化。
test('about metadata and tools require independent values',()=>{
 const row={method:'GET',path:'/api/server/about',status:200,response:{version:'v3.4.2',licensed:false,build:'actual',nodejs:'',ffmpeg:'7',extra:3}};
 const observations={build:{metadata:{build:'actual'},versions:{nodejs:'',ffmpeg:'7'}}};
 const view=canonicalInformation(row,observations);assert.equal(view.response.version,'v3.4.2');assert.equal(view.response.extra,3);
 for(const field of ['build','nodejs','ffmpeg']){const bad=structuredClone(row);bad.response[field]='wrong';assert.throws(()=>canonicalInformation(bad,observations));}
 const missing=structuredClone(row);delete missing.response.build;assert.throws(()=>canonicalInformation(missing,observations));
});

// 原始量必须落在独立文件系统采样间，展示量与百分比也要正确，不能仅保留字段形状就放行。
test('disk bytes need independent bracket and coherent presentation',()=>{
 const row={method:'GET',path:'/api/server/storage',operationId:'storage',status:200,response:{diskAvailableRaw:1024,diskSizeRaw:4096,diskUseRaw:2048,diskAvailable:'1.0 KiB',diskSize:'4.0 KiB',diskUse:'2.0 KiB',diskUsagePercentage:50}};
 const observations={disk:{storage:{before:{available:1024,free:2048,total:4096,blockSize:1024},after:{available:1024,free:2048,total:4096,blockSize:1024}}}};
 assert.equal(canonicalInformation(row,observations).response.diskUseRaw,'<independently-verified-diskUseRaw>');
 for(const[field,value]of [['diskAvailableRaw',2048],['diskUseRaw',3072],['diskUsagePercentage',0],['diskSize','5.0 KiB']]){const bad=structuredClone(row);bad.response[field]=value;assert.throws(()=>canonicalInformation(bad,observations));}
});
