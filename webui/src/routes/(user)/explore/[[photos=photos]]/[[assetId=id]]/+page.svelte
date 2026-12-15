<script lang="ts">
  import UserPageLayout from '#lib/components/layouts/UserPageLayout.svelte';
  import { authManager } from '#lib/managers/auth-manager.svelte.ts';
  import { t } from 'svelte-i18n';
  import { page } from '$app/state';
  import Studies from '../../../photography/Studies.svelte';
  import ExploreHome from './ExploreHome.svelte';

  const legacy = $derived(page.params.assetId || page.url.searchParams.get('theme'));
</script>

{#if legacy}
  <UserPageLayout title={$t('explore')}><Studies /></UserPageLayout>
{:else}
  <UserPageLayout>
    {#key authManager.user.id}<ExploreHome />{/key}
  </UserPageLayout>
{/if}
