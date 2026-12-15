<script lang="ts">
  import UserPageLayout from '#lib/components/layouts/UserPageLayout.svelte';
  import { t } from 'svelte-i18n';
  import Studies from './Studies.svelte';
</script>

<UserPageLayout title={$t('photography_research.entry')}><Studies /></UserPageLayout>
