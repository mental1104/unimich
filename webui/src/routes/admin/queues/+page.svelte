<script lang="ts">
  import AdminPageLayout from '#lib/components/layouts/AdminPageLayout.svelte';
  import { queueManager } from '#lib/managers/queue-manager.svelte.ts';
  import { getQueuesActions } from '#lib/services/queue.service.ts';
  import { QueueName } from '@immich/sdk';
  import { CommandPaletteDefaultProvider, type ActionItem } from '@immich/ui';
  import { onMount } from 'svelte';
  import { t } from 'svelte-i18n';
  import type { PageData } from './$types';
  import ContentInventoryPanel from './ContentInventoryPanel.svelte';
  import PipelinePausePanel from './PipelinePausePanel.svelte';
  import QueueGraph from './QueueGraph.svelte';
  import QueuePanel from './QueuePanel.svelte';

  type Props = {
    data: PageData;
  };

  const { data }: Props = $props();

  onMount(() => queueManager.listen());

  const queues = $derived(queueManager.queues);
  let maintenance = $state(false);
  const { ResumePaused, CreateJob, ManageConcurrency } = $derived(getQueuesActions($t, queues));
  const commands: ActionItem[] = $derived([CreateJob, ManageConcurrency]);
</script>

<CommandPaletteDefaultProvider name={$t('admin.queues')} actions={commands} />

<AdminPageLayout breadcrumbs={[{ title: data.meta.title }]} actions={[ResumePaused, CreateJob, ManageConcurrency]}>
  <QueueGraph {queues} />
  <details bind:open={maintenance} class="mt-3 rounded-xl border border-gray-200 dark:border-gray-700">
    <summary class="cursor-pointer px-4 py-3 text-sm font-medium">{$t('pipeline.maintenance')}</summary>
    {#if maintenance}<div class="px-4 pb-4">
        <PipelinePausePanel />
        <ContentInventoryPanel />
        <QueuePanel
          {queues}
          only={[QueueName.VideoConversion, QueueName.StorageTemplateMigration, QueueName.Migration]}
        />
      </div>{/if}
  </details>
</AdminPageLayout>
