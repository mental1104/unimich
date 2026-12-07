/** 管理本次 OCR 黑盒验收的独立原版模型容器；仅连接两个归属明确的内部栈，只读挂载模型，不挂载图库或发布端口。 */
import assert from 'node:assert/strict';
import {execFileSync} from 'node:child_process';
import {createHash} from 'node:crypto';
import {readFileSync,writeFileSync,chmodSync,mkdirSync} from 'node:fs';
import {dirname,resolve} from 'node:path';
import {fileURLToPath} from 'node:url';

const[action,left,right,models,image]=process.argv.slice(2);assert(['start','stop','status'].includes(action)&&left?.startsWith('/')&&right?.startsWith('/')&&models?.startsWith('/')&&image,'Usage: ocr-engine-fixture.mjs start|stop|status /reference-state /candidate-state /ocr-models frozen-image');
const repository=resolve(dirname(fileURLToPath(import.meta.url)),'../../..'),modelDirectory=resolve(models),name='immich-contract-ocr-engine-20261204';
/** docker 把 args 作为独立参数执行并返回文本，不插入 shell，不输出任何环境凭据。 */
function docker(args){return execFileSync('docker',args,{encoding:'utf8',maxBuffer:8*1024*1024});}
const identities=[left,right].map(directory=>{const state=resolve(directory);assert(state!==repository&&!state.startsWith(repository+'/'));const identity=JSON.parse(readFileSync(resolve(state,'identity.json'),'utf8'));assert.equal(identity.project,'immich-contract-'+createHash('sha256').update(state).digest('hex').slice(0,10));const network=JSON.parse(docker(['network','inspect',identity.project+'_default']))[0];assert(network.Internal);return identity;});
const imageID=docker(['image','inspect',image,'--format','{{.Id}}']).trim();
/** inspect 返回本工具唯一容器，缺失时返回 undefined；不把 Docker 权限等其他失败误认为容器不存在。 */
function inspect(){const ids=docker(['ps','-aq','--filter','name=^/'+name+'$']).trim();return ids?JSON.parse(docker(['inspect',ids]))[0]:undefined;}
/** owned 校验 container 的冻结镜像、任务标签、只读模型挂载和两个内部网络；任何差异拒绝 start/stop。 */
function owned(container){assert(container);assert.equal(container.Image,imageID);assert.equal(container.Config.Labels['immich.contract.purpose'],'ocr-20261204');assert.equal(container.Mounts.length,1);assert.equal(container.Mounts[0].Source,modelDirectory);assert.equal(container.Mounts[0].Destination,'/cache/ocr');assert.equal(container.Mounts[0].RW,false);assert.deepEqual(container.HostConfig.PortBindings,{});assert.deepEqual(Object.keys(container.NetworkSettings.Networks).sort(),identities.map(x=>x.project+'_default').sort());}
let container=inspect();
if(action==='start'){
 if(!container){docker(['run','-d','--name',name,'--label','immich.contract.purpose=ocr-20261204','--network',identities[0].project+'_default','--network-alias','ocr-engine','--cpu-shares','128','--memory','2g','--mount','type=bind,source='+modelDirectory+',target=/cache/ocr,readonly','-e','MACHINE_LEARNING_CACHE_FOLDER=/cache','-e','MACHINE_LEARNING_REQUEST_THREADS=1','-e','MACHINE_LEARNING_MODEL_INTER_OP_THREADS=1','-e','MACHINE_LEARNING_MODEL_INTRA_OP_THREADS=1',imageID]);docker(['network','connect','--alias','ocr-engine',identities[1].project+'_default',name]);container=inspect();}
 owned(container);if(!container.State.Running)docker(['start',name]);
 // 模型路径属于 Docker daemon 主机，当前 Agent 文件系统不一定挂载它；在已验证只读容器内检查。
 docker(['exec',name,'test','-f','/cache/ocr/PP-OCRv5_mobile/detection/model.onnx']);
 docker(['exec',name,'test','-f','/cache/ocr/PP-OCRv5_mobile/recognition/model.onnx']);
}else{owned(container);if(action==='stop'&&container.State.Running){const output=resolve(dirname(resolve(left)),'ocr-engine-fixture-evidence');mkdirSync(output,{recursive:true,mode:0o700});chmodSync(output,0o700);writeFileSync(resolve(output,'engine.log'),docker(['logs','--timestamps',name]));docker(['stop','--time','10',name]);}}
container=inspect();owned(container);console.log(JSON.stringify({container:name,image:imageID,running:container.State.Running,readOnlyModels:true,publishedPorts:false,networks:Object.keys(container.NetworkSettings.Networks)}));
