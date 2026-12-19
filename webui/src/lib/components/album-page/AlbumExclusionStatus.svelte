<script lang="ts">
  import { savingExclusions } from '#lib/queries/album-category.query.ts';
  import { Icon } from '@immich/ui';
  import { mdiEyeOffOutline, mdiLoading } from '@mdi/js';
  import { t } from 'svelte-i18n';

  let { albumKey, excluded }: { albumKey: string; excluded: boolean } = $props();
  const saving = $derived(savingExclusions.has(albumKey));
</script>

{#if saving || excluded}
  <span
    role="status"
    class="me-1 inline-flex items-center gap-1 align-middle text-xs"
    title={saving ? $t('album_exclusion_saving') : $t('album_excluded')}
  >
    {#if saving}<Icon icon={mdiLoading} size="16" class="motion-safe:animate-spin" />{$t('album_exclusion_saving')}
    {:else}<Icon icon={mdiEyeOffOutline} size="16" /><span class="sr-only">{$t('album_excluded')}</span>{/if}
  </span>
{/if}
