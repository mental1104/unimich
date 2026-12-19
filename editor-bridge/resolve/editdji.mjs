// EditDJI 11d9942 的 files.id 是文件内容 SHA-256。只接受本批已登记的 UUID 视频。
import { createHash } from "node:crypto";
import {
  createReadStream,
  readFileSync,
  statSync,
  writeFileSync,
} from "node:fs";
import { basename, dirname, join, resolve } from "node:path";
import { DatabaseSync } from "node:sqlite";
import { pathToFileURL } from "node:url";
import assert from "node:assert/strict";

const xml = (s) =>
  s
    .replaceAll("&", "&amp;")
    .replaceAll('"', "&quot;")
    .replaceAll("<", "&lt;")
    .replaceAll(">", "&gt;");
const rate = (fps) => {
  assert(Number.isFinite(fps) && fps >= 1 && fps <= 240, "Invalid fps");
  if (Number.isInteger(fps)) return [fps, 1];
  const n = Math.round((fps * 1001) / 1000) * 1000;
  assert(Math.abs(n / 1001 - fps) < 0.00051, "Unsupported fps");
  return [n, 1001];
};

export async function convert(board, db, folder, originals) {
  const [n, d] = rate(board.fps);
  const time = (f) => (f === 0 ? "0s" : `${f * d}/${n}s`);
  const frame = (s) => {
    assert(Number.isFinite(s) && s >= 0);
    const f = Math.round((s * n) / d);
    assert(
      Number.isSafeInteger(f) && Math.abs(f - (s * n) / d) < 0.001,
      "Unaligned cut",
    );
    return f;
  };
  const [w, h] = board.size;
  assert([w, h].every((v) => Number.isSafeInteger(v) && v > 0));
  const resources = [
    `<format id="r1" frameDuration="${time(1)}" width="${w}" height="${h}"/>`,
  ];
  const assets = new Map(),
    clips = [];
  const query = db.prepare("SELECT path,info,size FROM files WHERE id=?");
  let cursor = 0;
  for (const shot of board.shots) {
    const { clipId: id } = shot;
    assert(typeof id === "string" && /^[a-f0-9]{64}$/.test(id));
    assert(!shot.freeze && (shot.speed ?? 1) === 1, "Only straight cuts");
    const start = frame(shot.start),
      end = frame(shot.end);
    const a = frame(shot.sourceIn),
      b = frame(shot.sourceOut);
    assert(
      start === cursor && end > start && b - a === end - start,
      "Non-contiguous or retimed cut",
    );
    if (!assets.has(id)) {
      const rows = query
        .all(id)
        .filter((r) => dirname(resolve(r.path)) === resolve(folder));
      assert(rows.length === 1, "Missing or ambiguous clip in selection");
      const row = rows[0],
        name = basename(row.path);
      assert(
        /^[0-9a-f]{8}(-[0-9a-f]{4}){3}-[0-9a-f]{12}\.(mp4|mov|m4v)$/i.test(
          name,
        ),
        "Expected Unimich UUID video",
      );
      const path = join(resolve(originals), name);
      for (const source of new Set([path, resolve(folder, name)])) {
        const stat = statSync(source);
        assert(
          stat.isFile() && stat.size > 0 && stat.size === row.size,
          "Size mismatch",
        );
        const hash = createHash("sha256");
        for await (const chunk of createReadStream(source)) hash.update(chunk);
        assert.equal(hash.digest("hex"), id, "Original changed");
      }
      const info = JSON.parse(row.info);
      assert.deepEqual(rate(info.fps), [n, d], "Mixed frame rates");
      assert(Number.isFinite(info.duration) && info.duration > 0);
      const duration = Math.floor((info.duration * n) / d + 0.001);
      const ref = "a" + (assets.size + 1);
      const format = "f" + ref;
      assert([info.w, info.h].every((v) => Number.isSafeInteger(v) && v > 0));
      resources.push(
        `<format id="${format}" frameDuration="${time(1)}" width="${info.w}" height="${info.h}"/>`,
        `<asset id="${ref}" name="${name}" start="0s" duration="${time(duration)}" hasVideo="1" format="${format}" hasAudio="${info.audio ? 1 : 0}"><media-rep kind="original-media" src="${xml(pathToFileURL(path).href)}"/></asset>`,
      );
      assets.set(id, { ref, duration, name });
    }
    const asset = assets.get(id);
    assert(b <= asset.duration, "Cut exceeds source");
    clips.push(
      `<asset-clip ref="${asset.ref}" name="${asset.name}" offset="${time(start)}" start="${time(a)}" duration="${time(b - a)}"/>`,
    );
    cursor = end;
  }
  assert(cursor > 0, "Empty board");
  return `<?xml version="1.0" encoding="UTF-8"?>
<!DOCTYPE fcpxml>
<fcpxml version="1.9"><resources>${resources.join("\n")}</resources>
<library><event name="Unimich"><project name="EditDJI"><sequence format="r1" duration="${time(cursor)}" tcStart="0s" tcFormat="NDF">
<spine>${clips.join("\n")}</spine></sequence></project></event></library></fcpxml>\n`;
}

if (import.meta.main) {
  const [board, catalog, folder, originals, out] = process.argv.slice(2);
  assert(
    out?.endsWith(".fcpxml"),
    "Usage: node editdji.mjs shots.json media.db batch Originals new.fcpxml",
  );
  const db = new DatabaseSync(catalog, { readOnly: true });
  try {
    const result = await convert(
      JSON.parse(readFileSync(board, "utf8")),
      db,
      folder,
      originals,
    );
    writeFileSync(out, result, { flag: "wx", mode: 0o600 });
  } finally {
    db.close();
  }
}
