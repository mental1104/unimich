import { test } from "node:test";
import assert from "node:assert/strict";
import { mkdtempSync, rmSync, writeFileSync } from "node:fs";
import { tmpdir } from "node:os";
import { join } from "node:path";
import { DatabaseSync } from "node:sqlite";
import { createHash } from "node:crypto";
import { convert } from "./editdji.mjs";

test("EditDJI selection to Resolve", async (t) => {
  const root = mkdtempSync(join(tmpdir(), "editdji-"));
  const db = new DatabaseSync(":memory:");
  t.after(() => {
    db.close();
    rmSync(root, { recursive: true });
  });
  const file = join(root, "12345678-1234-1234-1234-123456789abc.mp4");
  writeFileSync(file, "abc");
  const id = createHash("sha256").update("abc").digest("hex");
  db.exec(
    "create table files(path text primary key,id text,size integer,mtime integer,info text)",
  );
  db.prepare("insert into files values (?,?,3,0,?)").run(
    file,
    id,
    JSON.stringify({ fps: 29.97, duration: 5, w: 3840, h: 2160, audio: true }),
  );
  const shot = {
    clipId: id,
    start: 0,
    end: 1.001,
    sourceIn: 1.001,
    sourceOut: 2.002,
  };
  const run = (patch = {}, dir = root, fps = 29.97) =>
    convert(
      {
        size: [1920, 1080],
        fps,
        shots: [
          { ...shot, ...patch },
          { ...shot, start: 1.001, end: 2.002 },
        ],
      },
      db,
      dir,
      root,
    );
  const xml = await run();
  assert.equal(xml.match(/<asset /g).length, 1);
  assert.equal(xml.match(/<asset-clip /g).length, 2);
  assert.match(xml, /offset="30030\/30000s" start="30030\/30000s"/);
  await assert.rejects(run({}, join(root, "other")), /Missing/);
  await assert.rejects(run({ sourceIn: 5.005, sourceOut: 6.006 }), /exceeds/);
  await assert.rejects(run({ speed: 2 }), /straight/);
  await assert.rejects(run({ start: 0.1 }), /Unaligned/);
  await assert.rejects(run({}, root, 30), /Unaligned/);
  await assert.rejects(run({}, root, 59.94), /Mixed/);
  writeFileSync(file, "xyz");
  await assert.rejects(run(), /changed/);
});
