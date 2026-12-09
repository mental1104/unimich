/** 将指定不可变本地Docker镜像导出为本地OCI布局，供独立共享BuildKit读取，不推送registry。
 * 参数为完整镜像sha256 ID与全新仓库外目录；保留原config和层字节，输出原config校验结果和OCI清单摘要。
 */
import assert from 'node:assert/strict';
import fs from 'node:fs';
import path from 'node:path';
import {createHash} from 'node:crypto';
import {execFileSync} from 'node:child_process';
import {fileURLToPath} from 'node:url';

/** digest 对公开镜像文件流式计算SHA256，不将大镜像整体载入内存；返回十六进制摘要。 */
async function digest(file){const hash=createHash('sha256');for await(const chunk of fs.createReadStream(file))hash.update(chunk);return hash.digest('hex');}

/** exportImage 在output保存Docker原始导出及其OCI硬链接视图，来源不变；失败保留现场，禁止覆盖已有目录。
 * source是精确config ID；只允许当前宿主的linux/amd64镜像，逐层核验原diff_id后才发布OCI索引。
 */
async function exportImage(source,output){
  assert.match(source||'',/^sha256:[a-f0-9]{64}$/);
  assert(output&&path.isAbsolute(output)&&!fs.existsSync(output),'Fresh absolute OCI output required');
  output=path.resolve(output);const repository=path.resolve(path.dirname(fileURLToPath(import.meta.url)),'../..');
  assert(output!==repository&&!output.startsWith(repository+path.sep),'OCI output must be outside repository');
  const image=JSON.parse(execFileSync('docker',['image','inspect',source]))[0];assert.equal(image.Id,source);
  assert.equal(image.Os,'linux');assert.equal(image.Architecture,'amd64');
  fs.mkdirSync(output,{recursive:true,mode:0o700});
  execFileSync('docker',['image','save','-o',path.join(output,'source.tar'),source],{stdio:'pipe'});
  const saved=path.join(output,'docker-save');fs.mkdirSync(saved);
  execFileSync('tar',['--no-same-owner','-xf',path.join(output,'source.tar'),'-C',saved],{stdio:'pipe'});
  const entries=JSON.parse(fs.readFileSync(path.join(saved,'manifest.json'),'utf8'));assert.equal(entries.length,1);
  const entry=entries[0],configFile=path.join(saved,entry.Config),config=JSON.parse(fs.readFileSync(configFile,'utf8'));
  assert.equal('sha256:'+await digest(configFile),source,'Source image config changed');
  assert.equal(entry.Layers.length,config.rootfs.diff_ids.length);
  const layout=path.join(output,'oci'),blobs=path.join(layout,'blobs/sha256');fs.mkdirSync(blobs,{recursive:true});
  fs.linkSync(configFile,path.join(blobs,source.slice(7)));
  const layers=[];
  for(const [index,name]of entry.Layers.entries()){
    const file=path.join(saved,name),hash=await digest(file);assert.equal('sha256:'+hash,config.rootfs.diff_ids[index],'Uncompressed layer checksum changed');
    const target=path.join(blobs,hash);if(!fs.existsSync(target))fs.linkSync(file,target);
    layers.push({mediaType:'application/vnd.oci.image.layer.v1.tar',digest:'sha256:'+hash,size:fs.statSync(file).size});
  }
  const manifest=Buffer.from(JSON.stringify({schemaVersion:2,mediaType:'application/vnd.oci.image.manifest.v1+json',config:{mediaType:'application/vnd.oci.image.config.v1+json',digest:source,size:fs.statSync(configFile).size},layers}));
  const hash=createHash('sha256').update(manifest).digest('hex');fs.writeFileSync(path.join(blobs,hash),manifest);
  fs.writeFileSync(path.join(layout,'oci-layout'),JSON.stringify({imageLayoutVersion:'1.0.0'}));
  fs.writeFileSync(path.join(layout,'index.json'),JSON.stringify({schemaVersion:2,manifests:[{mediaType:'application/vnd.oci.image.manifest.v1+json',digest:'sha256:'+hash,size:manifest.length,platform:{os:'linux',architecture:'amd64'},annotations:{'org.opencontainers.image.ref.name':'worker-base'}}]}));
  // OCI和原始层已完整核验，删除本任务重复tar中间件；层文件继续由OCI硬链接持有供共享构建器复用。
  fs.unlinkSync(path.join(output,'source.tar'));
  const receipt={sourceImage:source,manifest:'sha256:'+hash,layers:layers.length,layout,registryPush:false};
  fs.writeFileSync(path.join(output,'source.json'),JSON.stringify(receipt,null,2)+'\n');console.log(JSON.stringify(receipt));
}

await exportImage(...process.argv.slice(2));
