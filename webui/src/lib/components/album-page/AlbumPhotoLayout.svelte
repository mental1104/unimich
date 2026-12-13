<script lang="ts">
  import { Icon } from '@immich/ui';
  import { mdiViewGridOutline } from '@mdi/js';
  import { t } from 'svelte-i18n';
  import type { albumPhotoLayout } from './album-browse.svelte.ts';

  let { layout }: { layout: ReturnType<typeof albumPhotoLayout> } = $props();
</script>

<button
  type="button"
  aria-pressed={layout.square}
  title={$t('album_square_thumbnails')}
  class="flex h-10 shrink-0 items-center gap-1.5 rounded-full bg-gray-100 px-3 text-sm font-medium hover:bg-immich-primary/10 aria-pressed:bg-immich-primary aria-pressed:text-white dark:bg-gray-800 dark:aria-pressed:bg-immich-dark-primary dark:aria-pressed:text-immich-dark-bg"
  onclick={layout.toggle}
>
  <Icon icon={mdiViewGridOutline} size="18" />{$t('album_square_thumbnails')}
</button>
