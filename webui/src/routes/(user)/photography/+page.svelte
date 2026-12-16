<script lang="ts">
  import UserPageLayout from '#lib/components/layouts/UserPageLayout.svelte';
  import { Route } from '#lib/route.ts';
  import { t } from 'svelte-i18n';
  import Studies from './Studies.svelte';
</script>

<UserPageLayout title={$t('photography_research.entry')}
  ><a class="mx-auto block max-w-[1280px] px-4 pb-4 text-primary" href={Route.studio()}>← {$t('studio.title')}</a
  ><Studies /></UserPageLayout
>
