<script lang="ts">
  import type { NodeId } from '#lib/utils/asset-pipeline.ts';
  import { getBaseUrl } from '@immich/sdk';
  import { createQuery } from '@tanstack/svelte-query';
  import { t } from 'svelte-i18n';

  const sources = {
    first: 'pipeline.active_first',
    external: 'pipeline.active_external',
    internal: 'pipeline.active_internal',
    watch: 'pipeline.active_watch',
    scan: 'pipeline.active_scan',
  } as const;
  type Snapshot = {
    files: { name: string; source?: keyof typeof sources; batch?: boolean; sidecar?: boolean }[];
    unresolved: number;
    truncated: boolean;
  };
  let { node }: { node: NodeId } = $props();
  const supported = $derived(node !== 'mobile' && node !== 'web');
  const snapshot = createQuery(() => ({
    queryKey: ['pipeline-active-files', node],
    enabled: supported,
    gcTime: 0,
    retry: false,
    refetchInterval: 3000,
    queryFn: async ({ signal }): Promise<Snapshot> => {
      const response = await fetch(getBaseUrl() + '/fork/active-files?node=' + encodeURIComponent(node), {
        signal,
        credentials: 'include',
        cache: 'no-store',
      });
      if (!response.ok) throw new Error('Cannot read active files');
      return response.json();
    },
  }));
</script>

<section
  class="space-y-2 rounded-xl border border-gray-200 p-3 dark:border-gray-700"
  aria-label={$t('pipeline.active_files')}
>
  <div class="flex items-center justify-between gap-2">
    <h4 class="font-semibold">{$t('pipeline.active_files')}</h4>
    {#if supported}
      <button
        type="button"
        class="text-xs text-primary disabled:opacity-50"
        disabled={snapshot.isFetching}
        onclick={() => snapshot.refetch()}>{$t('refresh')}</button
      >
    {/if}
  </div>
  {#if !supported}
    <p class="text-xs text-gray-600 dark:text-gray-300">{$t('pipeline.no_upload_list')}</p>
  {:else if snapshot.isError}
    <p class="text-red-600 dark:text-red-300">{$t('pipeline.active_error')}</p>
  {:else if snapshot.data}
    {const result = $derived(snapshot.data)}
    {#if result.files.length}
      <ul class="max-h-48 divide-y divide-gray-200 overflow-y-auto dark:divide-gray-700">
        {#each result.files as file, index (index)}
          <li class="flex items-start gap-2 py-1.5">
            <span class="mt-1.5 size-1.5 shrink-0 rounded-full bg-blue-500"></span>
            <bdi class="min-w-0 grow break-all">{file.name}</bdi>
            {#if file.source && Object.hasOwn(sources, file.source)}<span class="shrink-0 text-xs text-primary"
                >{$t(sources[file.source])}</span
              >
            {:else if file.batch || file.sidecar}<span class="shrink-0 text-xs text-gray-600 dark:text-gray-300"
                >{file.sidecar ? 'XMP' : $t('pipeline.active_batch')}</span
              >{/if}
          </li>
        {/each}
      </ul>
    {:else if !result.unresolved && !result.truncated}
      <p class="text-gray-600 dark:text-gray-300">{$t('pipeline.active_empty')}</p>
    {/if}
    {#if result.unresolved}<p class="text-xs text-amber-700 dark:text-amber-300">
        {$t('pipeline.active_unresolved', { values: { count: result.unresolved } })}
      </p>{/if}
    {#if result.truncated}<p class="text-xs">{$t('pipeline.active_limit')}</p>{/if}
    {#if result.files.some((file) => file.batch && !file.source)}<p class="text-xs text-gray-600 dark:text-gray-300">
        {$t('pipeline.active_batch_hint')}
      </p>{/if}
  {:else}
    <p>{$t('loading')}</p>
  {/if}
</section>
