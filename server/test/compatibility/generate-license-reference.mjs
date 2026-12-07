/** 从原版 ConfigRepository 提取公开 RSA 公钥；不生成签名、不包含私钥，输出保留原环境分组。 */
import {readFileSync,writeFileSync} from 'node:fs';
import {dirname,resolve} from 'node:path';
import {fileURLToPath} from 'node:url';
import assert from 'node:assert/strict';
const root=resolve(dirname(fileURLToPath(import.meta.url)),'../../..');
const source=readFileSync(resolve(root,'server/src/repositories/config.repository.ts'),'utf8');
const result={};
for(const mode of ['production','staging']){
 const block=source.match(new RegExp(`const ${mode}Keys = \\{([\\s\\S]*?)\\n\\};`))?.[1];assert(block);
 result[mode]=Object.fromEntries(['client','server'].map(kind=>{const value=block.match(new RegExp(`${kind}:\\s*'([^']+)'`))?.[1];assert(value);return [kind,value];}));
}
writeFileSync(resolve(root,'server/go-api/internal/adapters/license/public-keys.json'),JSON.stringify(result,null,2)+'\n');
