<script lang="ts">
  import { offlinePlaces } from '#lib/managers/offline-places.svelte.ts';
  import PersonalPlaceModal from '#lib/modals/PersonalPlaceModal.svelte';
  import type { Position } from '#lib/utils/offline-places.ts';
  import { Icon, modalManager } from '@immich/ui';
  import { mdiBookmark, mdiBookmarkOutline } from '@mdi/js';
  import { t } from 'svelte-i18n';

  let { latitude, longitude }: Position = $props();
  const saved = $derived(offlinePlaces.personalAt({ latitude, longitude }));
  const label = $derived(saved ? $t('geo_personal_edit') : $t('geo_personal_add'));
  function edit() {
    const owner = offlinePlaces.account;
    if (owner) void modalManager.show(PersonalPlaceModal, { owner, point: { latitude, longitude }, saved });
  }
</script>

{#if offlinePlaces.account}
  <button
    type="button"
    data-testid="personal-place"
    class="flex size-9 shrink-0 items-center justify-center rounded-full text-primary hover:bg-primary/10"
    title={label}
    aria-label={label}
    onclick={edit}
  >
    <Icon icon={saved ? mdiBookmark : mdiBookmarkOutline} size="20" />
  </button>
{/if}
