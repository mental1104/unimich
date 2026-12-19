<script lang="ts">
  let { manual = false }: { manual?: boolean } = $props();
</script>

<span
  class="inline-flex shrink-0 items-center rounded-md px-2 py-0.5 text-xs font-semibold text-white {manual
    ? 'bg-emerald-700'
    : 'bg-violet-700'}">{manual ? '手动标注' : 'DAG 孵化'}</span
>
