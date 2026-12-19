<script lang="ts">
  import { queryClient } from '#lib/queries/client.ts';
  import { getSearchCatalogQuery } from '#lib/queries/search-preset.query.ts';
  import { duplicateTagsQuery } from '#lib/queries/tag-duplicates.query.ts';
  import type { Rule } from '#lib/queries/tag-rules.query.ts';
  import { duplicateIndex, type DraftCheck } from '#lib/utils/tag-duplicates.ts';
  import type { TagResponseDto } from '@immich/sdk';
  import { createQuery } from '@tanstack/svelte-query';

  let { draft, tags, rules = [] }: { draft: DraftCheck; tags?: TagResponseDto[]; rules?: Rule[] } = $props();
  const catalog = createQuery(
    () => ({ ...getSearchCatalogQuery(), retry: false, staleTime: 10_000 }),
    () => queryClient,
  );
  const existing = createQuery(
    () => ({ ...duplicateTagsQuery(), enabled: !tags }),
    () => queryClient,
  );
  const index = $derived(duplicateIndex(tags ?? existing.data ?? [], catalog.data?.presets ?? [], rules));
  const hints = $derived(index.hints(draft));
</script>

{#if hints.length}
  <div role="status" class="my-2 rounded-lg bg-primary/5 px-3 py-2 text-sm font-normal">
    {#each hints.slice(0, 3) as hint (hint)}<p class="wrap-break-word">{hint}</p>{/each}
    {#if hints.length > 3}<details>
        <summary class="cursor-pointer text-primary">另有 {hints.length - 3} 条建议</summary
        >{#each hints.slice(3) as hint (hint)}<p class="wrap-break-word">{hint}</p>{/each}
      </details>{/if}
  </div>
{/if}
{#if catalog.isError || (!tags && existing.isError)}<span class="text-xs opacity-70">部分重复检查暂不可用。</span>{/if}
