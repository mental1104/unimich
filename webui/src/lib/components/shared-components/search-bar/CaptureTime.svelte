<script lang="ts">
  import { t } from 'svelte-i18n';

  let {
    clock = $bindable(),
    label,
    disabled = false,
  }: { clock?: string; label: string; disabled?: boolean } = $props();
</script>

<label class="flex min-w-0 flex-col gap-1 text-sm">
  <span>{label} · {$t('time')} {clock?.slice(8) || new Intl.DateTimeFormat().resolvedOptions().timeZone}</span>
  <input
    type="time"
    step="1"
    {disabled}
    value={clock?.slice(0, 8) ?? ''}
    oninput={(e) => {
      clock = e.currentTarget.value || undefined;
    }}
    class="min-w-0 rounded-lg border bg-gray-100 p-2 disabled:opacity-50 dark:bg-gray-800"
  />
</label>
