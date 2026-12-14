<script lang="ts">
  import type { SubjectChoice, SubjectEntry } from '#lib/queries/framing.query.ts';
  import { Icon } from '@immich/ui';
  import { mdiLightbulbOutline } from '@mdi/js';
  import { t, type Translations } from 'svelte-i18n';
  import { containsPoint, hasHeat, measure, objectAt, region, subjectLight } from './photography.ts';

  let { review, choice, lighting }: { review: SubjectEntry['review']; choice: SubjectChoice; lighting: boolean } =
    $props();
  const first = $derived(choice.role === 'single' ? choice.points[0] : undefined);
  const object = $derived(first ? review.objects[objectAt(review, first)] : undefined);
  const spot = $derived(first && containsPoint(review.spots, first));
  const light = $derived(subjectLight(object?.delta ?? null));

  // 光影页展示的是原分析。换了主体以后不把原来的分组当作新主体的测量值。
  const tip = $derived.by((): Translations => {
    if (lighting) {
      if (review.light === 'layered') return 'photography.tip_layered';
      if (review.light === 'balanced') return 'photography.tip_balanced';
      return `photography.tip_${review.light}`;
    }
    if (choice.role === 'overall') return 'photography.tip_whole';
    if (choice.role === 'group') return 'photography.tip_group';
    if (light !== 'only') return `photography.tip_${light}`;
    return review.heat && hasHeat(review) ? 'photography.tip_focus' : 'photography.tip_plain';
  });
</script>

<section data-testid="review-insight" class="space-y-2" aria-live="polite">
  {#if lighting}
    <h2 class="text-xl font-semibold">{$t(`photography.${review.light}`)}</h2>
    <p>
      {#if review.light === 'layered'}
        {$t(review.bands[0] > review.bands[2] ? 'photography.top_bright' : 'photography.bottom_bright')}
      {:else}
        {$t(`photography.light_${review.light}`)}
      {/if}
    </p>
  {:else if first}
    <h2 class="flex flex-wrap items-baseline gap-2 text-xl font-semibold">
      {#if object}
        {$t(`photography.objects.${object.classId}` as Translations)}
      {:else}
        {$t(spot ? 'photography.hotspot' : 'photography.free_point')}
      {/if}
      <span class="text-sm font-normal text-slate-600 dark:text-slate-300">
        {$t(`photography.region_${region(first)}` as Translations)}
      </span>
    </h2>
    {#if object}
      <p>{$t(`photography.area_${light}`, { values: { area: measure(object.area) } })}</p>
    {:else if spot}
      <p>{$t('photography.spot_note')}</p>
    {:else}
      <p>{$t('photography.manual_note')}</p>
    {/if}
  {:else}
    <h2 class="text-xl font-semibold">
      {#if choice.role === 'overall'}{$t('photography.whole_title')}
      {:else if choice.role === 'group' && choice.points.length > 1}
        {$t('photography.group_title', { values: { count: choice.points.length } })}
      {:else}{$t('photography.unsure_title')}{/if}
    </h2>
    {#if choice.role === 'overall' && review.role === 'overall'}
      <p>{$t('photography.whole_note')}</p>
    {:else if choice.role === 'group' && review.role === 'group' && choice.points.length >= 2}
      <p>{$t('photography.group_note')}</p>
    {:else if choice.role === 'uncertain'}
      {#if review.spots[0]}
        <p>
          {$t('photography.lead_note', {
            values: { place: $t(`photography.region_${region(review.spots[0])}` as Translations) },
          })}
        </p>
      {:else}
        <p>{$t('photography.unsure_note')}</p>
      {/if}
    {/if}
  {/if}
  <div
    class="flex items-start gap-2 rounded-xl bg-immich-primary/5 px-3 py-2.5 text-sm/relaxed dark:bg-immich-dark-primary/10"
  >
    <Icon icon={mdiLightbulbOutline} size="18" class="mt-0.5 shrink-0 text-primary" />
    <p><span class="block font-semibold text-primary">{$t('photography.try')}</span>{$t(tip)}</p>
  </div>
</section>
