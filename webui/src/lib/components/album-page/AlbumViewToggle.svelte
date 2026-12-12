<script lang="ts">
  import { AlbumViewMode, albumViewSettings } from '#lib/stores/preferences.store.ts';
  import { Button, Text } from '@immich/ui';
  import { mdiFormatListBulletedSquare, mdiViewGridOutline } from '@mdi/js';
  import { t } from 'svelte-i18n';

  const handleChangeListMode = () => {
    $albumViewSettings.view =
      $albumViewSettings.view === AlbumViewMode.Cover ? AlbumViewMode.List : AlbumViewMode.Cover;
  };
</script>

<!-- Cover/List Display Toggle -->
{#if $albumViewSettings.view === AlbumViewMode.List}
  <Button
    aria-label={$t('covers')}
    leadingIcon={mdiViewGridOutline}
    onclick={() => handleChangeListMode()}
    size="small"
    variant="ghost"
    color="secondary"
  >
    <Text class="hidden md:block">{$t('covers')}</Text>
  </Button>
{:else}
  <Button
    aria-label={$t('list')}
    leadingIcon={mdiFormatListBulletedSquare}
    onclick={() => handleChangeListMode()}
    size="small"
    variant="ghost"
    color="secondary"
  >
    <Text class="hidden md:block">{$t('list')}</Text>
  </Button>
{/if}
<Button
  size="small"
  variant="ghost"
  aria-pressed={!($albumViewSettings.coversOnly ?? true)}
  onclick={() => ($albumViewSettings.coversOnly = !($albumViewSettings.coversOnly ?? true))}
  >{$t(($albumViewSettings.coversOnly ?? true) ? 'album_show_details' : 'album_covers_only')}</Button
>
