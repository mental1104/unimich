/** 从已固定的隔离参考镜像导出纯默认值/可见字段形状与 MIME 表，供 Go 编译嵌入；不读取账号配置或媒体。
 * 参数为参考 API 容器名，输出至本仓库 Go 应用层；运行时 Go 不依赖 Node 或参考 API。
 */
import assert from 'node:assert/strict';
import {execFileSync} from 'node:child_process';
import {createHash} from 'node:crypto';
import {readFileSync,writeFileSync,mkdirSync} from 'node:fs';
import {resolve} from 'node:path';
const name=process.argv[2];assert.match(name??'',/^immich-contract-[0-9a-f]{10}-api-1$/);
const inspection=JSON.parse(execFileSync('docker',['inspect',name],{encoding:'utf8'}))[0];assert.equal(inspection.Image,'sha256:ef5e7436f168ec59ea40a5d682bd57d4982b2398373bafacaa38280154870166');
// 本工具只支持已固定镜像对应的源；防止本地源已变化却仍导出旧编译结果。
for(const p of ['src/dtos/config.dto.ts','src/utils/mime-types.ts','src/constants.ts','src/services/storage-template.service.ts'])assert.deepEqual(readFileSync(resolve('server',p)),execFileSync('git',['show','dae0ca73b0a2d6310fa7005c53cac697ff73d7d0:server/'+p]));
const script="delete process.env.IMMICH_MACHINE_LEARNING_ENABLED;delete process.env.IMMICH_MACHINE_LEARNING_URL;const c=await import('./dist/dtos/config.dto.js');const m=await import('./dist/utils/mime-types.js');const z=await import('zod');const constants=await import('./dist/constants.js');const storage=await import('./dist/services/storage-template.service.js');const schema=z.toJSONSchema(c.AdminConfigDto.schema,{unrepresentable:'any',io:'input'});console.log(JSON.stringify({hls:{variants:constants.HLS_VARIANTS,h264:constants.H264_LEVELS,hevc:constants.HEVC_LEVELS,av1:constants.AV1_LEVELS,segmentDuration:constants.HLS_SEGMENT_DURATION,previewResolution:constants.HLS_PREVIEW_RESOLUTION,version:constants.HLS_VERSION},schema,models:Object.keys(constants.CLIP_MODEL_INFO),storageOptions:storage.StorageTemplateService.prototype.getStorageTemplateOptions.call({}),defaults:c.defaults,public:c.mapPublicConfig(c.defaults),user:c.mapUserConfig(c.defaults),media:Object.fromEntries(['video','image','sidecar'].map(k=>[k,Object.keys(m.mimeTypes[k])]))}));";
const data=JSON.parse(execFileSync('docker',['exec','-w','/usr/src/app/server',name,'node','--input-type=module','-e',script],{encoding:'utf8'}));
data.provenance={referenceImage:inspection.Image,sources:Object.fromEntries(['src/dtos/config.dto.ts','src/utils/mime-types.ts','src/constants.ts','src/services/storage-template.service.ts'].map(p=>[p,createHash('sha256').update(readFileSync(resolve('server',p))).digest('hex')]))};
const out=resolve('server/go-api/internal/application/serverdata');mkdirSync(out,{recursive:true});writeFileSync(resolve(out,'defaults.json'),JSON.stringify(data,null,2)+'\n');
