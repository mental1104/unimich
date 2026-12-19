<script lang="ts">
  import { t } from 'svelte-i18n';

  let { count }: { count: number } = $props();
</script>

<span
  class="pointer-events-none mt-1 rounded-full bg-black/65 px-2 py-0.5 text-xs font-semibold text-white tabular-nums"
  data-testid="album-total"
  title={$t('items_count', { values: { count } })}>{count}</span
>
