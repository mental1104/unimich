<script lang="ts">
  import { featureFlagsManager } from '#lib/managers/feature-flags-manager.svelte.ts';
  import { updateConcurrencyMutation } from '#lib/queries/config-admin.query.ts';
  import { QueueName, type AdminConfigJobDto } from '@immich/sdk';
  import { Button } from '@immich/ui';
  import { createMutation } from '@tanstack/svelte-query';
  import { t } from 'svelte-i18n';

  let { name, title, jobs }: { name: QueueName | 'timelineDate' | 'iphone'; title: string; jobs: AdminConfigJobDto } =
    $props();
  const save = createMutation(updateConcurrencyMutation);
  const limits: Record<string, { concurrency: number }> = $derived(jobs);
  const fixed = $derived(['iphone', QueueName.FacialRecognition, QueueName.DuplicateDetection].includes(name));
  const current = $derived(fixed ? 1 : limits[name]?.concurrency);
  const max = $derived(
    name === 'timelineDate' ? 8 : name === QueueName.MetadataExtraction ? 2_147_483_647 : Number.MAX_SAFE_INTEGER,
  );
  const byFile = $derived(featureFlagsManager.value.configFile);
  const label = $derived($t('admin.job_concurrency', { values: { job: title } }));
  let value = $derived<number | undefined>(current);
  const invalid = $derived(value === undefined || !Number.isSafeInteger(value) || value < 1 || value > max);
  const disabled = $derived(fixed || byFile || save.isPending || invalid || current === value);

  function submit(event: SubmitEvent) {
    event.preventDefault();
    if (disabled || value === undefined) return;
    save.mutate({ name, value });
  }
</script>

{#if current !== undefined}
  <form class="space-y-2 rounded-xl bg-gray-100 p-3 dark:bg-immich-dark-gray" onsubmit={submit}>
    <div class="flex flex-wrap items-center gap-2">
      <label class="flex grow items-center justify-between gap-2">
        <span class="font-medium">{label}</span>
        <input
          type="number"
          class="w-20 rounded-lg border border-gray-300 bg-white px-2 py-1.5 text-center tabular-nums focus:border-primary disabled:opacity-60 dark:border-gray-600 dark:bg-immich-dark-bg"
          min="1"
          {max}
          step="1"
          required
          disabled={fixed || byFile || save.isPending}
          bind:value
        />
      </label>
      {#if !fixed && !byFile}<Button size="small" type="submit" {disabled}>{$t('save')}</Button>{/if}
    </div>
    {#if fixed || byFile}
      <p class="text-xs text-gray-600 dark:text-gray-300">
        {$t(fixed ? 'admin.job_not_concurrency_safe' : 'admin.config_set_by_file')}
      </p>
    {:else if invalid}
      <p role="alert" class="text-xs text-red-600 dark:text-red-300">
        {$t('pipeline.concurrency_invalid')}{name === 'timelineDate' ? ` (1–${max})` : ''}
      </p>
    {:else if name === 'timelineDate'}
      <p class="text-xs text-gray-600 dark:text-gray-300">{label} · 1–{max}</p>
    {/if}
  </form>
{/if}
