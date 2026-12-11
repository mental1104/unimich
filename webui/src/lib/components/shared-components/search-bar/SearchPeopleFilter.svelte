<script lang="ts">
  import SearchPeopleSection from './SearchPeopleSection.svelte';

  let title = $state<string>();
</script>

<SearchPeopleSection bind:title parentPromise={undefined} />
