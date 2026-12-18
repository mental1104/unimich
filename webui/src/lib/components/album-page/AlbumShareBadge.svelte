<script lang="ts">
  import { authManager } from '#lib/managers/auth-manager.svelte.ts';
  import type { AlbumResponseDto } from '@immich/sdk';
  import { Icon } from '@immich/ui';
  import { mdiShareVariantOutline } from '@mdi/js';
  import { t } from 'svelte-i18n';

  let { album }: { album: AlbumResponseDto } = $props();
  const description = $derived.by(() => {
    const [owner, ...members] = album.albumUsers;
    if (!owner) return $t('shared');
    if (owner.user.id !== authManager.user.id) return $t('shared_by_user', { values: { user: owner.user.name } });
    const recipients = members.map(({ user }) => user.name);
    if (album.hasSharedLink) recipients.push($t('shared_link_app_bar_title'));
    return [$t('shared_by_you'), ...recipients].join(' · ');
  });
</script>

<span
  role="img"
  aria-label={description}
  title={description}
  data-testid="album-share-badge"
  class="pointer-events-auto inline-flex shrink-0 items-center justify-center rounded-full bg-black/60 p-1 text-white"
>
  <Icon icon={mdiShareVariantOutline} size="16" />
</span>
