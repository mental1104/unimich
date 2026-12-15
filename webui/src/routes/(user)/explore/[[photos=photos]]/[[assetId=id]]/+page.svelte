<script lang="ts">
  import UserPageLayout from '#lib/components/layouts/UserPageLayout.svelte';
  import { t } from 'svelte-i18n';
  import Studies from '../../../photography/Studies.svelte';
</script>

<UserPageLayout title={$t('explore')}><Studies /></UserPageLayout>
