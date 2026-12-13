<script lang="ts">
  import BottomInfo from '#lib/components/shared-components/side-bar/BottomInfo.svelte';
  import RecentAlbums from '#lib/components/shared-components/side-bar/RecentAlbums.svelte';
  import SavedSearchesSidebar from '#lib/components/shared-components/side-bar/SavedSearchesSidebar.svelte';
  import SidebarGroupHeader from '#lib/components/shared-components/side-bar/SidebarGroupHeader.svelte';
  import Sidebar from '#lib/components/sidebar/Sidebar.svelte';
  import { authManager } from '#lib/managers/auth-manager.svelte.ts';
  import { savedSearchSidebarManager as tree } from '#lib/managers/saved-search-sidebar-manager.svelte.ts';
  import { createPreloadedQuery } from '#lib/queries/client.ts';
  import { getUserConfigQuery } from '#lib/queries/config-user.query.ts';
  import { Route } from '#lib/route.ts';
  import { recentAlbumVisits, recentAlbumsDropdown } from '#lib/stores/preferences.store.ts';
  import { isQueueRoute } from '#lib/utils/navigation.ts';
  import { NavbarItem } from '@immich/ui';
  import {
    mdiAccount,
    mdiAccountOutline,
    mdiCards,
    mdiCardsOutline,
    mdiFolderOutline,
    mdiHeart,
    mdiHeartOutline,
    mdiImageAlbum,
    mdiImageMultiple,
    mdiImageMultipleOutline,
    mdiInboxArrowDownOutline,
    mdiLink,
    mdiMagnify,
    mdiMap,
    mdiMapOutline,
    mdiShuffleVariant,
    mdiTagMultipleOutline,
    mdiTrayFull,
    mdiUploadOutline,
    mdiVideoOutline,
  } from '@mdi/js';
  import { t } from 'svelte-i18n';
  import { page } from '$app/state';

  $effect(() => {
    const account = authManager.user.id;
    const ruleId = page.url.pathname.startsWith(Route.savedSearches()) ? page.url.searchParams.get('ruleId') : null;
    const id = ruleId ? 'smart:' + ruleId : page.params.albumId;
    if (!id) return;
    const visits = $recentAlbumVisits[account] ?? [];
    if (visits[0] !== id) $recentAlbumVisits[account] = [id, ...visits.filter((item) => item !== id)].slice(0, 3);
  });

  const query = createPreloadedQuery(getUserConfigQuery);
  const config = $derived(query.data);

  $effect(() => {
    if (page.url.pathname.startsWith(Route.savedSearches())) $recentAlbumsDropdown = true;
  });
</script>

<Sidebar ariaLabel={$t('primary')}>
  <NavbarItem title={$t('photos')} href={Route.photos()} icon={mdiImageMultipleOutline} activeIcon={mdiImageMultiple} />
  <NavbarItem title={$t('random_photos')} href={Route.randomPhotos()} icon={mdiShuffleVariant} />
  <NavbarItem title={$t('videos')} href={Route.videos()} icon={mdiVideoOutline} />

  <NavbarItem title={$t('explore')} href={Route.explore()} icon={mdiMagnify} />

  <NavbarItem title={$t('favorites')} href={Route.favorites()} icon={mdiHeartOutline} activeIcon={mdiHeart} />

  <SidebarGroupHeader
    title={$t('albums')}
    href={Route.albums()}
    icon={mdiImageAlbum}
    flipped
    active={page.url.pathname === Route.albums() || page.url.pathname.startsWith(Route.savedSearches())}
    toggleLabel={$t('albums_toggle')}
    controls="recent-albums"
    bind:expanded={$recentAlbumsDropdown}
  />
  {#if $recentAlbumsDropdown}
    <div id="recent-albums">
      {#if !tree.search.trim()}<RecentAlbums />{/if}
      <div class="ps-4"><SavedSearchesSidebar /></div>
    </div>
  {/if}

  <NavbarItem title={$t('pending_albums')} href={Route.pendingAlbums()} icon={mdiInboxArrowDownOutline} />

  {#if config.map.enabled}
    <NavbarItem title={$t('map')} href={Route.map()} icon={mdiMapOutline} activeIcon={mdiMap} />
  {/if}

  {#if authManager.preferences.memories.enabled && authManager.preferences.memories.sidebarWeb}
    <NavbarItem title={$t('memories')} href={Route.memories()} icon={mdiCardsOutline} activeIcon={mdiCards} />
  {/if}

  {#if authManager.preferences.people.enabled && authManager.preferences.people.sidebarWeb}
    <NavbarItem title={$t('people')} href={Route.people()} icon={mdiAccountOutline} activeIcon={mdiAccount} />
  {/if}

  {#if authManager.preferences.sharedLinks.enabled && authManager.preferences.sharedLinks.sidebarWeb}
    <NavbarItem title={$t('shared_links')} href={Route.sharedLinks()} icon={mdiLink} />
  {/if}

  {#if authManager.preferences.tags.enabled && authManager.preferences.tags.sidebarWeb}
    <NavbarItem title={$t('tags')} href={Route.tags()} icon={{ icon: mdiTagMultipleOutline, flipped: true }} />
  {/if}

  {#if authManager.preferences.recentlyAdded.sidebarWeb}
    <NavbarItem
      title={$t('recently_added')}
      href={Route.recentlyAdded()}
      icon={{ icon: mdiUploadOutline, flipped: true }}
    />
  {/if}

  {#if authManager.preferences.folders.enabled && authManager.preferences.folders.sidebarWeb}
    <NavbarItem title={$t('folders')} href={Route.folders()} icon={{ icon: mdiFolderOutline, flipped: true }} />
  {/if}

  {#if authManager.user.isAdmin}
    <NavbarItem
      title={$t('admin.queues')}
      href={Route.queues()}
      icon={mdiTrayFull}
      active={isQueueRoute(page.route.id)}
    />
  {/if}

  <BottomInfo />
</Sidebar>
