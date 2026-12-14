<script lang="ts">
  import { authManager } from '#lib/managers/auth-manager.svelte.ts';
  import { executeMutation, queryClient } from '#lib/queries/client.ts';
  import { getReferencesQuery, previewRepair, repairMutation, type RepairPlan } from '#lib/queries/pending.query.ts';
  import type { SearchPreset } from '#lib/queries/search-preset.query.ts';
  import { getAssetMediaUrl } from '#lib/utils.ts';
  import { correctionAction, type PendingPhoto, type VisualMatch } from '#lib/utils/pending-groups.ts';
  import { AssetMediaSize } from '@immich/sdk';
  import { Button } from '@immich/ui';
  import { onDestroy } from 'svelte';
  import { t } from 'svelte-i18n';

  let {
    item,
    targets,
    recommended,
    match,
    busy = $bindable(),
    onDone,
  }: {
    item: PendingPhoto;
    targets: SearchPreset[];
    recommended?: SearchPreset;
    match?: VisualMatch;
    busy: boolean;
    onDone: () => void;
  } = $props();
  let id = $state(recommended?.id ?? '');
  const preset = $derived(targets.find((p) => p.id === id));
  const action = $derived(preset && correctionAction(item, preset));
  const references = $derived(preset && action ? queryClient.query(getReferencesQuery(preset)) : undefined);
  let plan = $state<RepairPlan>();
  let blocked = $state(false);
  let uncertain = $state(false);
  const controller = new AbortController();
  onDestroy(() => controller.abort());
  function choose(target: string) {
    id = target;
    plan = undefined;
    blocked = false;
  }
  async function check() {
    if (!action || busy) return;
    busy = true;
    blocked = false;
    try {
      const response = await previewRepair({ assetId: item.id, presetId: id, action }, controller.signal);
      if (response.from !== item.originalPath || response.applied || !response.proof) throw new Error('Source changed');
      plan = response;
    } catch {
      blocked = true;
    } finally {
      busy = false;
    }
  }
  async function apply() {
    if (!plan || busy || !action) return;
    busy = true;
    try {
      const result = await executeMutation(repairMutation, [
        { assetId: item.id, presetId: id, action, confirm: plan.proof },
      ]);
      if (result?.applied) {
        onDone();
      } else {
        uncertain = true;
      }
    } finally {
      busy = false;
      plan = undefined;
    }
  }
</script>

{#if targets.length > 0 && item.type === 'IMAGE'}
  <div class="space-y-2 border-t pt-3 text-sm">
    <label class="block font-medium" for="pending-target">{$t('pending_check_target')}</label>
    <select
      id="pending-target"
      value={id}
      disabled={busy || uncertain}
      onchange={(e) => choose(e.currentTarget.value)}
      class="w-full max-w-full truncate rounded-lg border bg-transparent p-2 dark:bg-immich-dark-bg"
    >
      <option value="">{$t('pending_choose_target')}</option>
      {#each targets as target (target.id)}
        <option value={target.id}>{target.name}</option>
      {/each}
    </select>
    {#if preset}
      <p class="text-xs break-all text-gray-600 dark:text-gray-300">{preset.conditions.directory?.path}</p>
      {#if match && match.presetId === id}
        <p>{$t('pending_similarity', { values: { score: match.score.toFixed(3), gap: match.margin.toFixed(3) } })}</p>
        {#if match.margin < 0.01}<p class="font-medium text-amber-700 dark:text-amber-300">
            {$t('pending_close_matches')}
          </p>{/if}
      {/if}
      {#if references}
        {#await references then examples}
          {#if examples.length}
            <p class="text-xs">{$t('pending_references')}</p>
            <div class="grid grid-cols-3 gap-1">
              {#each examples as photo (photo.id)}
                <img
                  src={getAssetMediaUrl({ id: photo.id, size: AssetMediaSize.Thumbnail })}
                  alt={photo.originalFileName}
                  class="aspect-video w-full rounded-md object-cover"
                />
              {/each}
            </div>
          {/if}
        {:catch}
          <p>{$t('pending_reference_error')}</p>
        {/await}
      {/if}
      {#if uncertain}
        <p role="alert" class="text-amber-700 dark:text-amber-300">{$t('pending_uncertain')}</p>
      {:else if !action}
        <p>{$t('pending_incompatible')}</p>
      {:else if !authManager.user.isAdmin}
        <p>{$t('pending_admin_only')}</p>
      {:else if plan}
        <div class="space-y-2 rounded-lg bg-amber-50 p-3 text-amber-950 dark:bg-amber-950 dark:text-amber-100">
          <p>{$t('pending_confirm_file')}</p>
          <p class="font-mono text-xs break-all" dir="auto">{plan.from}</p>
          <p class="font-mono text-xs font-bold break-all" dir="auto">→ {plan.to}</p>
          <div class="flex flex-wrap gap-1">
            <Button disabled={busy} onclick={apply}
              >{action === 'directory' ? $t('pending_move') : $t('pending_rename')}</Button
            >
            <Button variant="ghost" disabled={busy} onclick={() => (plan = undefined)}>{$t('cancel')}</Button>
          </div>
        </div>
      {:else}
        <p class="text-xs">{$t('pending_safe')}</p>
        {#if blocked}<p role="alert" class="text-amber-700 dark:text-amber-300">{$t('pending_blocked')}</p>{/if}
        <Button variant="outline" disabled={busy} onclick={check}
          >{action === 'directory' ? $t('pending_preview_move') : $t('pending_preview_prefix')}</Button
        >
      {/if}
    {/if}
  </div>
{/if}
