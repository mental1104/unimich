import { AnalysisError } from 'src/media-ai/contract.js';
import { legacyExactSource, mediaAiGroupId } from 'src/media-ai/group-identity.js';
import { originalChecksums, sourceUnchanged } from 'src/media-ai/media.js';
import { fingerprint, type MediaAiRepository } from 'src/media-ai/repository.js';

const maxMissing = 512;
const maxKnown = 4096;
const version = 'legacy-exact-v1';
type Photo = Awaited<ReturnType<MediaAiRepository['legacyExactPhotos']>>[number];
type Checksums = Awaited<ReturnType<typeof originalChecksums>>;

/** 同一目录 SHA-1 下的无校验和照片、实测内容与目录匹配项。 */
interface Candidate {
  originals: Array<{ photo: Photo; checksums: Checksums }>;
  known: Photo[];
}

/**
在独立库补查缺可信校验和的物理照片。只读原片，写入采用现有分组事务。
@param catalog 连接到持有当前所有者运行锁的独立库。
@param ownerId 当前授权整理的所属用户。
@param signal 中止读取；已完整提交的组可在下一次运行复用。
@returns 聚合计数，不含资产标识、校验和和路径。
*/
export async function recheckLegacyExact(catalog: MediaAiRepository, ownerId: string, signal: AbortSignal) {
  const missing = await catalog.legacyExactPhotos(ownerId, maxMissing + 1);
  if (missing.length > maxMissing) throw new Error('Too many photos missing trusted checksums for one recheck');
  const result = { scanned: missing.length, unreadable: 0, verified: 0, deferred: 0, published: 0, reused: 0 };
  const candidates = new Map<string, Candidate>();
  for (const photo of missing) {
    signal.throwIfAborted();
    try {
      const checksums = await originalChecksums(photo, signal);
      const candidate = candidates.get(checksums.sha1) ?? { originals: [], known: [] };
      candidate.originals.push({ photo, checksums });
      candidates.set(checksums.sha1, candidate);
    } catch {
      signal.throwIfAborted();
      result.unreadable++;
    }
  }
  const known = await catalog.legacyExactPhotos(ownerId, maxKnown + 1, candidates.keys().toArray());
  if (known.length > maxKnown) throw new Error('Too many matching photos for one legacy checksum recheck');
  for (const photo of known) candidates.get(photo.sourceChecksum ?? '')?.known.push(photo);

  for (const [sha1, { originals, known }] of candidates) {
    signal.throwIfAborted();
    if (originals.length + known.length < 2) continue;
    const reference = originals[0].checksums;
    const physical = [...originals];
    const members = [...originals.map(({ photo }) => photo), ...known].sort((a, b) => a.id.localeCompare(b.id));
    try {
      // 目录 SHA-1 只用来召回；确认时重新读取物理候选，且至少两份物理原片必须一致。
      for (const photo of known) {
        if (!photo.backupSourceId) physical.push({ photo, checksums: await originalChecksums(photo, signal) });
      }
      if (
        physical.length < 2 ||
        members.length > 512 ||
        physical.some(
          ({ checksums }) =>
            checksums.sha1 !== sha1 || checksums.sha256 !== reference.sha256 || checksums.bytes !== reference.bytes,
        )
      ) {
        result.deferred++;
        continue;
      }
      const id = mediaAiGroupId(ownerId, 'exact_duplicate', sha1);
      const ids = members.map(({ id }) => id);
      const inputFingerprint = fingerprint([
        version,
        sha1,
        reference.sha256,
        members.map(({ id, sourceRevision }) => [id, sourceRevision]),
      ]);
      const previous = await catalog.db
        .selectFrom('fork_asset_ai_group')
        .select('inputFingerprint')
        .where('id', '=', id)
        .executeTakeFirst();
      if (previous?.inputFingerprint === inputFingerprint) {
        result.verified++;
        result.reused++;
        continue;
      }
      if (previous) {
        // 读取失败或范围变化时不能以较小的候选覆盖已有组，旧成员与决定继续保留。
        const missingMember = await catalog.db
          .selectFrom('fork_asset_ai_group_member')
          .select('assetId')
          .where('groupId', '=', id)
          .where('active', '=', true)
          .where('assetId', 'not in', ids)
          .executeTakeFirst();
        if (missingMember) {
          result.deferred++;
          continue;
        }
      }
      for (const { photo, checksums } of physical) {
        if (!(await sourceUnchanged(photo, checksums))) throw new AnalysisError('source_changed');
      }
      signal.throwIfAborted();
      await catalog.saveGroup(null, {
        id,
        ownerId,
        candidate: { kind: 'exact_duplicate', sources: ['source_checksum', legacyExactSource], ids },
        memberRevisions: new Map(members.map(({ id, sourceRevision }) => [id, sourceRevision])),
        inputFingerprint,
        version,
        provider: { id: 'checksum', model: 'sha1-and-sha256' },
        review: {
          accepted: true,
          confidence: 1,
          reason: 'Physical originals have matching content digests and lengths',
          members: ids.map((_, index) => ({
            imageIndex: index,
            rank: index + 1,
            recommendation: index === 0 ? 'primary_keep' : 'duplicate_candidate',
            selectionReason: 'Identical content; stable display order',
            comparison: ['Content checksum matched'],
          })),
        },
      });
      result.verified++;
      result.published++;
    } catch (error) {
      signal.throwIfAborted();
      // 目录或文件变化、文件不可读可延后这一组。数据库故障则交给命令报错。
      if (!(error instanceof AnalysisError)) throw error;
      result.deferred++;
    }
  }
  return result;
}
