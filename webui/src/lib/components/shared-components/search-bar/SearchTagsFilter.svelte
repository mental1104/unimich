<script lang="ts">
  import SearchTagsSection from './SearchTagsSection.svelte';

  let title = $state<string>();
</script>

<SearchTagsSection bind:title parentPromise={undefined} />
