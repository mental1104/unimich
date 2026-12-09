/** 从冻结 worker 提取 cron 日期参考的 MIT 许可及来源摘要，不引入 Node 运行依赖或复制自有 TS 服务。 */
import {execFileSync} from 'node:child_process';
import {createHash} from 'node:crypto';
import {mkdirSync,writeFileSync} from 'node:fs';
import {dirname,resolve} from 'node:path';
import {fileURLToPath} from 'node:url';
const image='sha256:253a55c778013c7aaf16ad84415b6d4d4286cbef677679e7fc59bf2597ec2273';
const script=String.raw`const fs=require('fs'),path=require('path'),r=require('module').createRequire('/usr/src/app/server/package.json'),base=path.dirname(r.resolve('cron/package.json'));process.stdout.write(JSON.stringify({package:r('cron/package.json'),license:fs.readFileSync(path.join(base,'LICENSE'),'utf8'),reference:fs.readFileSync(r.resolve('cron/dist/time.js'),'utf8')}));`;
const result=JSON.parse(execFileSync('docker',['run','--rm','--network','none','--entrypoint','node',image,'-e',script],{encoding:'utf8',maxBuffer:1024*1024}));
const output=resolve(dirname(fileURLToPath(import.meta.url)),'../runtime/notices/cron');mkdirSync(output,{recursive:true});writeFileSync(resolve(output,'LICENSE'),result.license);
const source={image,package:'cron',version:result.package.version,repository:result.package.repository,reference:'dist/time.js:getNextDateFrom',referenceSha256:createHash('sha256').update(result.reference).digest('hex'),nativePort:'internal/adapters/schedule/worker_version.go',scope:'fixed hourly version-check expression; no Node runtime dependency'};
writeFileSync(resolve(output,'SOURCE.json'),JSON.stringify(source,null,2)+'\n');console.log(JSON.stringify({kind:'worker_version_cron_notice',version:source.version,referenceSha256:source.referenceSha256}));
