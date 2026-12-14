<script lang="ts">
  import { reviewTopics, type ReviewTopic } from '#lib/components/asset-viewer/photography.ts';
  import { Route } from '#lib/route.ts';
  import { Icon } from '@immich/ui';
  import { mdiBrightness6, mdiCompareHorizontal, mdiImageFilterCenterFocus } from '@mdi/js';
  import { t } from 'svelte-i18n';

  let { active }: { active?: ReviewTopic } = $props();
  const icons = { subjects: mdiImageFilterCenterFocus, lighting: mdiBrightness6, scenes: mdiCompareHorizontal };
</script>

<nav aria-label={$t('photography.title')} class="mx-auto max-w-[1500px] px-2 md:px-4">
  {#if !active}
    <h2 class="mt-3 mb-2 font-semibold">{$t('photography.title')}</h2>
  {/if}
  <div class="grid grid-cols-3 gap-2 md:gap-4">
    {#each reviewTopics as topic (topic)}
      <a
        href={Route.explore(topic)}
        data-testid={'review-' + topic}
        aria-current={active === topic ? 'page' : undefined}
        class="flex min-w-0 flex-col items-center gap-1 rounded-2xl bg-subtle px-1 py-3 text-center transition-colors hover:bg-immich-primary/15 aria-[current=page]:bg-immich-primary/15 aria-[current=page]:text-primary md:flex-row md:gap-3 md:px-4 md:text-start dark:aria-[current=page]:bg-immich-dark-primary/15"
      >
        <span class="text-primary"><Icon icon={icons[topic]} size="24" /></span>
        <span class="text-xs font-semibold sm:text-sm md:text-base">
          {$t(`photography.${topic}`)}
          {#if !active}
            <span class="hidden text-xs font-normal text-slate-600 md:block dark:text-slate-300"
              >{$t(`photography.${topic}_hint`)}</span
            >
          {/if}
        </span>
      </a>
    {/each}
  </div>
</nav>
