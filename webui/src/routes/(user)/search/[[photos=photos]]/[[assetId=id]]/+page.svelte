<script lang="ts">
  import { albumBrowse } from '#lib/components/album-page/album-browse.svelte.ts';
  import SearchResults from '#lib/components/search/SearchResults.svelte';
  import type { PageProps } from './$types';

  let { data }: PageProps = $props();
  const scope = $derived.by(() => {
    const current = data.scope;
    if (!current) return;
    const browse = current.preset
      ? albumBrowse('smart:' + current.preset.id, current.preset.conditions)
      : albumBrowse(current.albumId);
    return { ...current, browse: browse.query };
  });
</script>

<div class="h-dvh immich-scrollbar overflow-y-auto overscroll-contain"><SearchResults {scope} /></div>
