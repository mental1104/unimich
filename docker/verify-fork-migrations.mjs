import { execFileSync } from "node:child_process";
import { readFileSync, readdirSync } from "node:fs";
import { basename } from "node:path";

const folder = "server/db/history/src/schema/migrations";
const expected = readdirSync(folder)
  .filter((name) => name.endsWith(".ts"))
  .map((name) => basename(name, ".ts"))
  .sort();
const actual = readFileSync(`${folder}/ORDER`, "utf8").trim().split("\n");
if (JSON.stringify(actual) !== JSON.stringify(expected)) {
  throw new Error(
    "Migration ORDER must list every migration exactly once, sorted by name.",
  );
}

// 官方迁移可以插入较早的时间戳，但已发布的迁移文件不得重命名、删除或改写。
const baseline = process.argv[2];
if (baseline) {
  // 允许用户授权的归档目录迁移，但原迁移名称及每个字节必须与旧路径/新路径的基线完全相同。
  const previous = execFileSync('git', ['ls-tree', '-r', '--name-only', baseline, '--', folder, 'server/src/schema/migrations'], {encoding:'utf8'}).trim().split('\n').filter(file=>file.endsWith('.ts'));
  for (const file of previous) {
    const name=basename(file), target=`${folder}/${name}`;
    const original=execFileSync('git',['show',`${baseline}:${file}`]);
    if (!original.equals(readFileSync(target))) throw new Error(`Previously published migration changed: ${name}`);
  }
}
console.log(
  `Verified ${actual.length} fork/upstream migrations${baseline ? ` against ${baseline}` : ""}.`,
);
