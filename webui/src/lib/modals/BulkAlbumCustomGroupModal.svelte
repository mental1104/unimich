<script lang="ts">
  import { executeMutation } from '#lib/queries/client.ts';
  import { moveSmartAlbumsMutation, resolveAlbumFolder, type SearchPreset } from '#lib/queries/search-preset.query.ts';
  import { handleUpdateAlbumsCustomGroup } from '#lib/services/album.service.ts';
  import { Field, FormModal, Input } from '@immich/ui';
  import { mdiFolderEditOutline } from '@mdi/js';
  import { t } from 'svelte-i18n';

  type Props = {
    albumIds: string[];
    selectedPresets?: SearchPreset[];
    groupNames?: string[];
    onDone: () => void;
    onClose: () => void;
  };

  let { albumIds, selectedPresets = [], groupNames = [], onDone, onClose }: Props = $props();
  let customGroupName = $state('');

  const onSubmit = async () => {
    const name = customGroupName.trim();
    if (selectedPresets.length > 0) {
      const folderId = await resolveAlbumFolder(name);
      if (
        folderId === undefined ||
        !(await executeMutation(moveSmartAlbumsMutation, [{ presets: selectedPresets, folderId }]))
      )
        return;
    }
    const success = albumIds.length === 0 || (await handleUpdateAlbumsCustomGroup(albumIds, name || null));
    if (success) {
      onDone();
      onClose();
    }
  };
</script>

<FormModal
  icon={mdiFolderEditOutline}
  title={$t('bulk_custom_group_title', { values: { count: albumIds.length + selectedPresets.length } })}
  size="medium"
  {onClose}
  {onSubmit}
>
  <div class="m-4">
    <Field label={$t('custom_group')} description={$t('bulk_custom_group_description')}>
      <datalist id="album-groups"
        >{#each groupNames as name (name)}<option value={name}></option>{/each}</datalist
      ><Input list="album-groups" bind:value={customGroupName} placeholder={$t('custom_group_placeholder')} />
    </Field>
  </div>
</FormModal>
