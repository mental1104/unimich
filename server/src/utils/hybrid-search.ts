import { sql, type Expression, type Kysely, type RawBuilder } from 'kysely';
import type { DB } from 'src/schema/index.js';
import { tokenizeForSearch } from 'src/utils/database.js';

/** 原文用于完整文字匹配；最多八个词用于部分命中，不改变文字编码器的输入。 */
export interface HybridQuery {
  query: string;
  terms: string[];
}

const STOP_WORDS = new Set([
  '的',
  '和',
  '在',
  '有',
  '一个',
  '一张',
  '照片',
  '图片',
  '画面',
  'photo',
  'picture',
  'image',
  'the',
  'of',
  'in',
  'on',
  'and',
  'with',
]);
const segmenter = new Intl.Segmenter('zh', { granularity: 'word' });

/** @param query 用户原始文字。@returns 规范化字面检索计划；否定句不把被否定对象提升为明确命中。 */
export function buildHybridQuery(query: string): HybridQuery {
  const normalized = query.normalize('NFKC').trim().toLowerCase();
  if (normalized.length > 256 || /没有|不含|不是|不要|无雪|\b(?:without|not|no)\b/iu.test(normalized))
    return { query: normalized, terms: [] };
  // 短中文名称常被通用分词器拆成单字；保留“宝可梦”等完整词，避免单字制造弱命中。
  if (/^\p{Script=Han}{1,4}$/u.test(normalized)) return { query: normalized, terms: [normalized] };
  const terms = new Set<string>();
  for (const part of segmenter.segment(normalized)) {
    if (part.isWordLike && part.segment.length >= 2 && !STOP_WORDS.has(part.segment)) terms.add(part.segment);
    if (terms.size === 8) break;
  }
  return { query: normalized, terms: [...terms] };
}

/** 国家名称桥接仅使用当前 Node ICU；无翻译模型、外部请求或查询持久化。 */
let countryAliases: Map<string, string[]> | undefined;

/** @param term 规范化词。@returns 同一国家的中英文名称；普通词返回空列表。 */
function countryNames(term: string): string[] {
  if (!countryAliases) {
    countryAliases = new Map();
    const chinese = new Intl.DisplayNames(['zh-Hans'], { type: 'region' });
    const english = new Intl.DisplayNames(['en'], { type: 'region' });
    for (let first = 65; first <= 90; first++) {
      for (let second = 65; second <= 90; second++) {
        const code = String.fromCodePoint(first, second);
        const zh = chinese.of(code);
        const en = english.of(code);
        if (!zh || !en || zh === code || en === code) continue;
        const aliases = [zh.toLowerCase(), en.toLowerCase()];
        for (const alias of aliases) countryAliases.set(alias, aliases);
      }
    }
  }
  return countryAliases.get(term) ?? [];
}

/** @param value 固定列或内部表达式。@param term 已规范化字面值。@returns 字面包含条件，百分号和下划线不作为通配符。 */
function contains(value: RawBuilder<unknown>, term: string): RawBuilder<boolean> {
  // 只转义 LIKE 特殊字符，保留既有 f_unaccent(column) GIN 索引的可用性。
  const pattern = '%' + term.replaceAll(/[\\%_]/g, String.raw`\$&`) + '%';
  return sql<boolean>`f_unaccent(${value}) ILIKE f_unaccent(${pattern})`;
}

/** 文字证据先于向量相似度；所有渠道沿用调用方的同一个鉴权、锁定和筛选范围。 */
export class HybridSearch {
  /** @param db 当前只读查询事务。 */
  constructor(private db: Kysely<DB>) {}

  /** @param query 文字计划。@param viewingUserId 当前用户，只能使用此用户的人物名称；缺省则不搜人物。@returns 带词位掩码和完整命中标志的字面候选 SQL，不截断高优先级结果。 */
  private async keywordQuery(query: HybridQuery, viewingUserId?: string): Promise<RawBuilder<unknown>> {
    const placeGroups: string[][] = [];
    for (const term of query.terms) {
      // 复用已有 GeoNames 别名索引，避免为中文地点另行加载模型。
      const result =
        term.length < 2
          ? { rows: [] }
          : await sql<{ name: string }>`SELECT name FROM geodata_places
        WHERE (f_unaccent(name) %>> ${term} OR f_unaccent("alternateNames") %>> ${term})
        AND (lower(f_unaccent(name))=${term} OR ${term}=ANY(string_to_array(lower(f_unaccent("alternateNames")),',')))
        ORDER BY id LIMIT 8`.execute(this.db);
      const places = result.rows;
      placeGroups.push([...new Set([term, ...countryNames(term), ...places.map((place) => place.name.toLowerCase())])]);
    }
    /** @param matches 每个原词的命中条件。@returns 八位掩码，用于跨渠道计算去重词覆盖率。 */
    const mask = (matches: RawBuilder<boolean>[]) =>
      sql<number>`(${sql.join(
        matches.map((match, index) => sql`CASE WHEN ${match} THEN ${1 << index} ELSE 0 END`),
        sql` + `,
      )})`;
    /** @param fields 固定白名单列。@param terms 同一个词的别名。@returns 任意字段包含任意别名的条件。 */
    const fieldsMatch = (fields: string[], terms: string[]) =>
      sql<boolean>`(${sql.join(
        fields.flatMap((field) => terms.map((term) => contains(sql.ref(field), term))),
        sql` OR `,
      )})`;
    const channels = [
      {
        source: 'text',
        table: 'asset_exif x',
        id: 'x.assetId',
        fields: ['x.description'],
        groups: query.terms.map((term) => [term]),
      },
      {
        source: 'place',
        table: 'asset_exif x',
        id: 'x.assetId',
        fields: ['x.city', 'x.state', 'x.country'],
        groups: placeGroups,
      },
      {
        source: 'file',
        table: 'asset a',
        id: 'a.id',
        fields: ['a.originalFileName'],
        groups: query.terms.map((term) => [term]),
      },
    ];
    const routes = channels.map(({ source, table, id, fields, groups }) => {
      const matches = groups.map((terms) => fieldsMatch(fields, terms));
      const complete = fieldsMatch(fields, [query.query]);
      return sql`SELECT ${sql.ref(id)} AS id,${mask(matches)} AS mask,${complete} AS complete,${source} AS source
        FROM ${sql.raw(table)}
        WHERE ${complete} OR ${sql.join(matches, sql` OR `)}`;
    });
    // OCR 聚合只包含当前可见文字；严格包含既有分词，模糊相似不冒充明确命中。
    const ocrMatches = query.terms.map((term) => contains(sql.ref('o.text'), tokenizeForSearch(term).join(' ')));
    const ocrComplete = contains(sql.ref('o.text'), tokenizeForSearch(query.query).join(' '));
    routes.push(sql`SELECT o."assetId" AS id,${mask(ocrMatches)} AS mask,${ocrComplete} AS complete,'ocr' AS source
      FROM ocr_search o WHERE ${ocrComplete} OR ${sql.join(ocrMatches, sql` OR `)}`);
    if (viewingUserId) {
      const personMatches = query.terms.map((term) => contains(sql.ref('p.name'), term));
      const personComplete = contains(sql.ref('p.name'), query.query);
      routes.push(sql`SELECT f."assetId" AS id,${mask(personMatches)} AS mask,${personComplete} AS complete,'person' AS source
        FROM person p JOIN asset_face f ON f."personGroupId"=p."personGroupId"
        WHERE p."ownerId"=${viewingUserId} AND NOT p."isHidden" AND f."deletedAt" IS NULL AND f."isVisible"
        AND (${personComplete} OR ${sql.join(personMatches, sql` OR `)})`);
    }
    return sql`${sql.join(routes, sql` UNION ALL `)}`;
  }

  /** @param pagination 当前页跳过数及大小。@param eligible 已鉴权资产 ID 查询。@param embedding 同模型文字向量。@param query 字面计划。@param viewingUserId 当前用户的人物命名空间。@returns 有序 ID 和后续标志；全部字面命中都在纯向量结果之前，不受固定候选数截断。 */
  async search(
    pagination: { skip: number; take: number },
    eligible: Expression<{ id: string }>,
    embedding: string,
    query: HybridQuery,
    viewingUserId?: string,
  ) {
    const keywords =
      query.terms.length > 0
        ? await this.keywordQuery(query, viewingUserId)
        : sql`SELECT NULL::uuid AS id,0 AS mask,false AS complete,'' AS source WHERE false`;
    const { rows } = await sql<{ total: number; ids: string[]; excluded: string[] }>`WITH lexical AS MATERIALIZED (
        SELECT e.id,bit_or(m.mask) AS mask,bool_or(coalesce(m.complete,false)) AS complete,count(DISTINCT m.source) AS sources,
          max(CASE WHEN m.source IN ('person','text') THEN 3 WHEN m.source='ocr' THEN 2 ELSE 1 END) AS priority
        FROM (${keywords}) m JOIN (${eligible}) e ON e.id=m.id GROUP BY e.id
      ), literal_page AS MATERIALIZED (
        SELECT id,complete,mask,priority,sources
        FROM lexical ORDER BY complete DESC,bit_count(mask::bit(8)) DESC,priority DESC,sources DESC,id
        LIMIT ${pagination.take + 1} OFFSET ${pagination.skip}
      ) SELECT (SELECT count(*)::int FROM lexical) AS total,
        ARRAY(SELECT id FROM literal_page ORDER BY complete DESC,bit_count(mask::bit(8)) DESC,priority DESC,sources DESC,id) AS ids,
        CASE WHEN (SELECT count(*) FROM literal_page)<=${pagination.take}
          THEN ARRAY(SELECT id FROM lexical) ELSE '{}'::uuid[] END AS excluded`.execute(this.db);
    const { ids, total, excluded } = rows[0];
    if (ids.length <= pagination.take) {
      // 已测得动态 LIMIT/反连接会让规划器放弃 ANN、扫描全部向量；把页预算作为常量绑定。
      const exclusion = excluded.length > 0 ? sql`AND e.id <> ALL(${`{${excluded}}`}::uuid[])` : sql``;
      const tail = await sql<{ id: string }>`SELECT e.id FROM (${eligible}) e
        JOIN smart_search s ON s."assetId"=e.id WHERE true ${exclusion}
        ORDER BY s.embedding <=> ${embedding}::vector,e.id
        LIMIT ${pagination.take + 1 - ids.length} OFFSET ${Math.max(0, pagination.skip - total)}`.execute(this.db);
      ids.push(...tail.rows.map((row) => row.id));
    }
    return { ids: ids.slice(0, pagination.take), hasNextPage: ids.length > pagination.take };
  }
}
