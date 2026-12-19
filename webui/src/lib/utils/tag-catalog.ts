import type { SearchPreset, SearchPresetCatalog } from '#lib/queries/search-preset.query.ts';
import type { TagUsage } from '#lib/queries/tag-usage.query.ts';
import type { SearchPresetConditions } from '#lib/utils/search-presets.ts';
import type { TagResponseDto } from '@immich/sdk';

function referencedTags(rule: SearchPresetConditions): string[] {
  return [...(rule.tagIds ?? []), ...(rule.anyOf ?? []).flatMap((child) => referencedTags(child))];
}

export function tagCatalog(tags: TagResponseDto[], catalog?: SearchPresetCatalog, usage?: TagUsage[]) {
  const folders = new Map(catalog?.folders.map((f) => [f.id, f.name]));
  const references = new Map<string, SearchPreset[]>();
  for (const preset of catalog?.presets ?? []) {
    for (const id of new Set(referencedTags(preset.conditions))) {
      references.set(id, [...(references.get(id) ?? []), preset]);
    }
  }
  const counts = new Map<string, TagUsage[]>();
  for (const row of usage ?? []) {
    if (!row.concept) counts.set(row.id, [...(counts.get(row.id) ?? []), row]);
  }
  // 只有同名标签需要同时展示父路径。按完整目录边界筛选，避免混入同前缀的分类。
  const names = tags.map(({ value }) => value.split('/').at(-1) ?? value);
  const seen = new Set<string>();
  const duplicates = new Set<string>();
  for (const name of names) {
    if (seen.has(name)) duplicates.add(name);
    seen.add(name);
  }
  return tags.map((tag, index) => {
    const name = names[index];
    const parent = tag.value.slice(0, Math.max(0, tag.value.lastIndexOf('/')));
    const refs = references.get(tag.id) ?? [];
    const groups = [...new Set(refs.map((r) => folders.get(r.folderId ?? '') ?? '未分组'))];
    const sources = counts.get(tag.id) ?? [];
    return {
      tag,
      name,
      parent,
      duplicate: duplicates.has(name),
      refs,
      groups,
      sources,
      total: sources.reduce((sum, s) => sum + s.count, 0),
      search: [tag.value, ...groups, ...refs.map((r) => r.name)].join(' ').toLowerCase(),
    };
  });
}
