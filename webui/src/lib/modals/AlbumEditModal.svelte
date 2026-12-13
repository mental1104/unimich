<script lang="ts">
  import AlbumCover from '#lib/components/album-page/AlbumCover.svelte';
  import { getAlbumCategoriesQuery } from '#lib/queries/album-category.query.ts';
  import { getAllAlbumsQuery, updateAlbumInfoMutation } from '#lib/queries/album.query.ts';
  import { executeMutation, queryClient } from '#lib/queries/client.ts';
  import { getSearchCatalogQuery } from '#lib/queries/search-preset.query.ts';
  import { ensureAlbumGroup } from '#lib/services/album-group.service.ts';
  import { categoryFor, groupLabel } from '#lib/utils/album-directory.ts';
  import type { AlbumResponseDto } from '@immich/sdk';
  import { Field, FormModal, Input, Textarea } from '@immich/ui';
  import { mdiRenameOutline } from '@mdi/js';
  import { createQuery } from '@tanstack/svelte-query';
  import { t } from 'svelte-i18n';

  type Props = {
    album: AlbumResponseDto;
    onClose: () => void;
  };

  let { album, onClose }: Props = $props();

  let albumName = $state(album.albumName);
  const directory = createQuery(getAlbumCategoriesQuery, () => queryClient);
  const catalog = createQuery(getSearchCatalogQuery, () => queryClient);
  const albums = createQuery(getAllAlbumsQuery, () => queryClient);
  const source = album.customGroupName?.trim() || '';
  let customGroupName = $derived(groupLabel(directory.data, source));
  let description = $state(album.description);

  const onSubmit = async () => {
    let key = source;
    if (customGroupName.trim() !== groupLabel(directory.data, source)) {
      if (!directory.data || !catalog.data || !albums.data) return;
      const category = categoryFor(directory.data, source);
      const keys = [
        ...albums.data.map((a) => a.customGroupName?.trim() || ''),
        ...catalog.data.folders.map((f) => f.name.trim()),
      ];
      const newGroup = customGroupName.trim()
        ? await ensureAlbumGroup(directory.data, keys, category, customGroupName.trim())
        : '';
      if (newGroup === undefined) return;
      key = newGroup;
    }
    await executeMutation(
      updateAlbumInfoMutation,
      [
        {
          id: album.id,
          updateAlbumDto: {
            albumName,
            customGroupName: key || null,
            description: description || null,
          },
        },
      ],
      { onSuccess: onClose },
    );
  };
</script>

<FormModal icon={mdiRenameOutline} title={$t('edit_album')} size="medium" {onClose} {onSubmit}>
  <div class="m-4 flex items-center gap-8">
    <AlbumCover {album} class="hidden size-50 shadow-lg sm:flex" />

    <div class="flex grow flex-col gap-4">
      <Field label={$t('album_name')}>
        <Input bind:value={albumName} />
      </Field>

      <Field label={$t('custom_group')} description={$t('custom_group_description')}>
        <Input bind:value={customGroupName} placeholder={$t('custom_group_placeholder')} />
      </Field>

      <Field label={$t('description')}>
        <Textarea bind:value={description} />
      </Field>
    </div>
  </div>
</FormModal>
