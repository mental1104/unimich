<script lang="ts">
  import { assetViewerManager } from '#lib/managers/asset-viewer-manager.svelte.ts';
  import { locale } from '#lib/stores/preferences.store.ts';
  import { Button } from '@immich/ui';
  import { mdiCommentOutline } from '@mdi/js';
  import { t } from 'svelte-i18n';

  let { numberOfComments }: { numberOfComments: number } = $props();
</script>

<div class="flex items-center justify-center gap-1 rounded-full border bg-subtle/70 p-1">
  <Button
    title={$t('activity')}
    onclick={() => assetViewerManager.toggleActivityPanel()}
    leadingIcon={mdiCommentOutline}
    shape="round"
    size="large"
    variant="ghost"
    color="secondary"
    class="p-3 text-base"
  >
    {#if numberOfComments}
      {numberOfComments.toLocaleString($locale)}
    {/if}
  </Button>
</div>
