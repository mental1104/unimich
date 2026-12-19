// Run with Node 22.13+ from ios/. SQLite query microbenchmark, no device or private library.
import { DatabaseSync } from 'node:sqlite';
import assert from 'node:assert/strict';
const db = new DatabaseSync(':memory:');
db.exec('CREATE TABLE assets(id TEXT PRIMARY KEY, capture REAL NOT NULL, doc TEXT, summary TEXT); CREATE INDEX capture_sort ON assets(capture DESC,id)');
const filter = "lower(json_extract(doc,'$.ownerId'))='fixture' AND json_extract(doc,'$.type')='IMAGE'";
const query = (condition) => db.prepare(`SELECT id,summary FROM assets WHERE ${filter} ${condition} ORDER BY capture DESC,id LIMIT ?`);
const baseline = query('').sourceSQL;
const offset = db.prepare(baseline + ' OFFSET ?');
const same = query('AND capture=(SELECT capture FROM assets WHERE id=?) AND id>?');
const older = query('AND capture<(SELECT capture FROM assets WHERE id=?)');
function seek(id) {
  if (!id) return offset.all(101, 0);
  const rows = same.all(id, id, 101);
  if (rows.length < 101) rows.push(...older.all(id, 101 - rows.length));
  return rows;
}
function measure(read) {
  const times = [];
  for (let i = 0; i < 101; i++) {
    const start = performance.now();
    read();
    times.push(performance.now() - start);
  }
  times.sort((a,b) => a-b);
  return [50,95,99].map(i => times[i].toFixed(3)).join('/');
}
for (const size of [0,10000,50000,100000]) {
  db.exec(`DELETE FROM assets;
    WITH RECURSIVE n(i) AS (SELECT 1 WHERE ${size}>0 UNION ALL SELECT i+1 FROM n WHERE i<${size})
    INSERT INTO assets SELECT printf('%08d',i), -((i-1)/137), '{"ownerId":"Fixture","type":"IMAGE"}', printf('%0256d',i) FROM n;`);
  const skip = Math.max(0, size-200);
  const id = skip ? String(skip).padStart(8,'0') : null;
  const before = () => offset.all(101,skip);
  const after = () => seek(id);
  assert.deepEqual(before(), after());
  console.log(size, skip, 'OFFSET vs seek ms P50/P95/P99', measure(before), measure(after));
}
db.close();
