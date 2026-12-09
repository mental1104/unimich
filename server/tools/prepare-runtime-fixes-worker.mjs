/** 为当前不可变TS worker准备中文目录/schema修复上下文，不启动容器进程或执行数据库操作。
 * 输入来源完整sha256镜像ID与全新仓库外目录；只在最后覆盖中文资源和两个schema声明模块。
 */
import assert from 'node:assert/strict';
import fs from 'node:fs';
import os from 'node:os';
import path from 'node:path';
import {createHash} from 'node:crypto';
import {execFileSync} from 'node:child_process';
import {createRequire} from 'node:module';
import {fileURLToPath} from 'node:url';
import {gunzipSync} from 'node:zlib';

/** prepare 校验中文目录与来源底库一致，再从镜像既有index做最小声明补丁，不重编整个后台。
 * source为不可变镜像ID，output必须不存在且位于仓库外；失败保留输出便于诊断，临时容器/检查文件由本函数回收。
 */
function prepare(source,output){
  assert.match(source||'',/^sha256:[a-f0-9]{64}$/);
  assert(output&&path.isAbsolute(output)&&!fs.existsSync(output),'Fresh absolute context required');
  const server=path.resolve(path.dirname(fileURLToPath(import.meta.url)),'..');
  const repository=path.dirname(server);
  output=path.resolve(output);
  assert(!output.startsWith(repository+path.sep)&&output!==repository,'External build context required');
  const image=JSON.parse(execFileSync('docker',['image','inspect',source]))[0];assert.equal(image.Id,source);
  const data=fs.readFileSync(path.join(server,'resources/geodata-zh.json.gz'));
  const catalog=JSON.parse(gunzipSync(data));assert.equal(catalog.format,1);assert(catalog.rows.length>0);
  const temp=fs.mkdtempSync(path.join(os.tmpdir(),'unimich-worker-resource-check-'));
  let container;
  try{
    // 只创建未启动的镜像容器，不连接生产网络或挂载原片；其匿名卷仅由本次检查创建。
    container=execFileSync('docker',['create','--network','none','--entrypoint','node',source],{encoding:'utf8'}).trim();
    for(const name of ['countryInfo.txt','admin1CodesASCII.txt','cities500.txt']){
      const target=path.join(temp,name);execFileSync('docker',['cp',container+':/build/geodata/'+name,target]);
      const hash=createHash('sha256').update(fs.readFileSync(target)).digest('hex');
      assert.equal(hash,catalog.baseFiles[name],'Localized catalog snapshot mismatch: '+name);
    }
    const target=path.join(temp,'index.js');execFileSync('docker',['cp',container+':/usr/src/app/server/dist/schema/index.js',target]);
    const original=fs.readFileSync(target,'utf8');
    assert.equal((original.match(/\bfunctions = \[/g)||[]).length,1,'Expected one existing schema registry');
    assert(!original.includes('fork_content_inventory_generation'),'Source schema already contains declaration');
    const index="import { fork_content_inventory_generation } from './functions/fork-content-inventory.js';\n"+original.replace(/\bfunctions = \[/,'functions = [\n        fork_content_inventory_generation,');
    const ts=createRequire(path.join(server,'package.json'))('typescript');
    const declaration=ts.transpileModule(fs.readFileSync(path.join(server,'src/schema/functions/fork-content-inventory.ts'),'utf8'),{compilerOptions:{target:ts.ScriptTarget.ES2022,module:ts.ModuleKind.ES2022},reportDiagnostics:true});
    assert(!declaration.diagnostics?.some(row=>row.category===ts.DiagnosticCategory.Error),'Schema declaration compilation failed');
    fs.mkdirSync(output,{recursive:true,mode:0o700});
    fs.mkdirSync(path.join(output,'schema-fix/functions'),{recursive:true,mode:0o755});
    fs.chmodSync(path.join(output,'schema-fix'),0o755);
    fs.chmodSync(path.join(output,'schema-fix/functions'),0o755);
    fs.writeFileSync(path.join(output,'schema-fix/index.js'),index);
    fs.writeFileSync(path.join(output,'schema-fix/functions/fork-content-inventory.js'),declaration.outputText);
    const helper=ts.transpileModule(fs.readFileSync(path.join(server,'src/schema/migrated-functions.ts'),'utf8'),{compilerOptions:{target:ts.ScriptTarget.ES2022,module:ts.ModuleKind.ES2022},reportDiagnostics:true});
    assert(!helper.diagnostics?.some(row=>row.category===ts.DiagnosticCategory.Error),'Schema comparison helper compilation failed');
    fs.writeFileSync(path.join(output,'schema-fix/migrated-functions.js'),helper.outputText);
    const repositoryFile=path.join(temp,'database.repository.js');
    execFileSync('docker',['cp',container+':/usr/src/app/server/dist/repositories/database.repository.js',repositoryFile]);
    const repositorySource=fs.readFileSync(repositoryFile,'utf8');
    const marker='const drift = schemaDiff(source, target, {';
    assert.equal(repositorySource.split(marker).length,2,'Expected one schema comparison call');
    assert(!repositorySource.includes('alignContentInventoryFunction'),'Source repository already includes comparison helper');
    const repositoryPatched="import { alignContentInventoryFunction } from '../schema/migrated-functions.js';\n"+repositorySource.replace(marker,'alignContentInventoryFunction(source, target);\n        '+marker);
    fs.mkdirSync(path.join(output,'repository-fix'),{mode:0o755});fs.chmodSync(path.join(output,'repository-fix'),0o755);
    fs.writeFileSync(path.join(output,'repository-fix/database.repository.js'),repositoryPatched);
    fs.writeFileSync(path.join(output,'localized-zh.json.gz'),data);
    fs.copyFileSync(path.join(server,'resources/geodata-zh.LICENSE.txt'),path.join(output,'geodata-zh.LICENSE.txt'));
    for(const file of ['schema-fix/index.js','schema-fix/functions/fork-content-inventory.js','schema-fix/migrated-functions.js','repository-fix/database.repository.js','localized-zh.json.gz','geodata-zh.LICENSE.txt'])fs.chmodSync(path.join(output,file),0o644);
    const frozen='unimich-worker-resource-base:'+source.slice(7);execFileSync('docker',['tag',source,frozen]);
    fs.writeFileSync(path.join(output,'Dockerfile'),`ARG UNIMICH_WORKER_BASE=${frozen}\nFROM \${UNIMICH_WORKER_BASE}\nCOPY localized-zh.json.gz /build/geodata/localized-zh.json.gz\nCOPY geodata-zh.LICENSE.txt /licenses/geodata-zh.txt\nCOPY schema-fix/ /usr/src/app/server/dist/schema/\nCOPY repository-fix/ /usr/src/app/server/dist/repositories/\nARG UNIMICH_SOURCE_REVISION=unknown\nLABEL org.opencontainers.image.revision="\${UNIMICH_SOURCE_REVISION}"\n`);
    const receipt={sourceImage:source,localizedRows:catalog.rows.length,baseFiles:catalog.baseFiles,schemaFunction:'fork_content_inventory_generation',databaseWrites:0};
    fs.writeFileSync(output+'.source.json',JSON.stringify(receipt,null,2)+'\n',{mode:0o600});
    console.log(JSON.stringify({sourceImage:source,localizedRows:catalog.rows.length,baseFilesVerified:3,schemaModules:4}));
  }finally{
    if(container)execFileSync('docker',['rm','-v',container],{stdio:'pipe'});
    fs.rmSync(temp,{recursive:true,force:true});
  }
}

prepare(...process.argv.slice(2));
