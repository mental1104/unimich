<script lang="ts">
  import { reviewTopics, type ReviewTopic } from '#lib/components/asset-viewer/photography.ts';
  import { Route } from '#lib/route.ts';
  import { Icon } from '@immich/ui';
  import { mdiArrowRight, mdiBrightness6, mdiCompareHorizontal, mdiImageFilterCenterFocus } from '@mdi/js';
  import { t } from 'svelte-i18n';

  let { active }: { active?: ReviewTopic } = $props();
  const icons = { subjects: mdiImageFilterCenterFocus, lighting: mdiBrightness6, scenes: mdiCompareHorizontal };
</script>

<nav aria-label={$t('photography.title')} class="mx-auto max-w-[1500px] px-2 md:px-4">
  <div class="grid gap-2 md:grid-cols-3 md:gap-4" class:grid-cols-3={!!active}>
    {#each reviewTopics as topic (topic)}
      <a
        href={Route.photography(topic)}
        data-testid={'review-' + topic}
        aria-current={active === topic ? 'page' : undefined}
        class="group flex min-w-0 rounded-2xl bg-subtle transition-colors hover:bg-immich-primary/10 aria-[current=page]:bg-immich-primary/15 aria-[current=page]:text-primary dark:aria-[current=page]:bg-immich-dark-primary/15 {active
          ? 'flex-col items-center gap-1 px-1 py-3 text-center md:flex-row md:gap-3 md:px-4'
          : 'items-center gap-4 p-4 text-start md:flex-col md:items-start md:p-5'}"
      >
        <span class="flex shrink-0 items-center justify-between text-primary {active ? '' : 'md:w-full'}">
          <Icon icon={icons[topic]} size={active ? '22' : '28'} />
          {#if !active}<span class="hidden md:inline-flex"><Icon icon={mdiArrowRight} size="20" /></span>{/if}
        </span>
        <span class="font-semibold {active ? 'text-xs sm:text-sm md:text-base' : 'text-base md:text-lg'}">
          {$t(`photography.${topic}`)}
          {#if !active}
            <span class="mt-1 block text-sm font-normal text-slate-600 dark:text-slate-300"
              >{$t(`photography.${topic}_hint`)}</span
            >
          {/if}
        </span>
        {#if !active}<span class="ms-auto text-primary md:hidden"><Icon icon={mdiArrowRight} size="18" /></span>{/if}
      </a>
    {/each}
  </div>
</nav>
