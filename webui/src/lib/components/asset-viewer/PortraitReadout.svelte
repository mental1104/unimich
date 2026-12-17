<script lang="ts">
  import { t } from 'svelte-i18n';
  import { inFrame, projectPoint, type Crop, type Marker, type Rule } from './composition-geometry.ts';
  import { contains, portraitAxes, type Portrait, type portraitFrame } from './portrait-geometry.ts';

  let {
    subject,
    composition,
    crop,
    center,
    rule,
  }: { subject: Portrait; composition: ReturnType<typeof portraitFrame>; crop: Crop; center?: Marker; rule: Rule } =
    $props();
  let expanded = $state(false);
  const anchor = $derived(composition.anchor);
  const percent = (v: number) => Number((v * 100).toFixed(1)) + '%';
  const axes = $derived(portraitAxes(subject, crop, rule));
  const distance = (delta: number, axis: 'x' | 'y') => {
    if (Math.abs(delta) < 0.005) return $t('portrait_readout.aligned');
    const direction = axis === 'x' ? (delta < 0 ? 'left' : 'right') : delta < 0 ? 'above' : 'below';
    return $t(`portrait_readout.${direction}`, { values: { value: percent(Math.abs(delta)) } });
  };
  const projected = (point: Marker) => projectPoint(point, crop);
  const apart = $derived(subject.eyes && anchor && Math.abs(anchor.x - subject.eyes.x) / crop.scale >= 0.08);
  const outside = $derived(center && anchor?.box && inFrame(projected(center)) && !contains(anchor.box, center));
</script>

{#snippet position(point: Marker, color: string)}
  {const xy = $derived(projected(point))}
  <div class="row">
    <span><i style:background={color}></i>{$t(`composition_review.${point.kind}`)}</span>
    <strong>{inFrame(xy) ? percent(xy.x) + ' · ' + percent(xy.y) : $t('composition_review.outside')}</strong>
  </div>
{/snippet}

<details bind:open={expanded}>
  <summary>
    {$t(`portrait_readout.${composition.scale}`)}
    {#if composition.height !== undefined}
      <small>{$t('portrait_readout.height', { values: { value: percent(composition.height) } })}</small>
    {/if}
  </summary>
  {#if anchor}{@render position(anchor, 'var(--gold)')}{/if}
  {#if subject.eyes}{@render position(subject.eyes, '#e1b7ff')}{:else if subject.face}{@render position(
      subject.face,
      '#e1b7ff',
    )}{/if}
  {#if center}{@render position(center, 'var(--blue)')}{/if}
  {#if composition.top !== undefined && composition.bottom !== undefined}
    <div class="row">
      <span>{$t('portrait_readout.space')}</span>
      <strong>{percent(Math.max(0, composition.top))} · {percent(Math.max(0, composition.bottom))}</strong>
    </div>
  {/if}
  {#if axes}
    <div data-testid="composition-axes" class="axes">
      <div class="row">
        <span
          >{$t('portrait_readout.body_x')} · {$t(
            `portrait_readout.${axes.vertical === 0.5 ? 'middle_x' : axes.vertical < 0.5 ? 'left_line' : 'right_line'}`,
          )}</span
        >
        <strong>{distance(axes.dx, 'x')}</strong>
      </div>
      <div class="row">
        <span
          >{$t('portrait_readout.eye_y')} · {$t(
            `portrait_readout.${axes.horizontal === 0.5 ? 'middle_y' : axes.horizontal < 0.5 ? 'upper_line' : 'lower_line'}`,
          )}</span
        >
        <strong>{distance(axes.dy, 'y')}</strong>
      </div>
    </div>
  {/if}
</details>
{#if composition.nearJoint}
  <p class="warn">
    {$t('portrait_readout.joint_edge', { values: { joint: $t(`composition_review.${composition.nearJoint.kind}`) } })}
  </p>
{:else if composition.cropped}
  <p class="warn">{$t('portrait_readout.cut')}</p>
{/if}
{#if expanded && !composition.nearJoint && !composition.cropped}
  {#if subject.group}
    <p>{$t('portrait_readout.pick')}</p>
  {:else if !anchor}
    <p>{$t('portrait_readout.face_hint')}</p>
  {:else if apart}
    <p>{$t('portrait_readout.separate')}</p>
  {:else if outside}
    <p>{$t('portrait_readout.background')}</p>
  {:else if subject.silhouette}
    <p>{$t('portrait_readout.mask_hint')}</p>
  {:else}
    <p>{$t('portrait_readout.box_hint')}</p>
  {/if}
{/if}

<style>
  .axes {
    margin-top: 10px;
    padding: 3px 10px 9px;
    border-radius: 8px;
    background: #10151c;
  }
  .axes strong {
    color: var(--gold);
  }
  summary,
  .row,
  .row span {
    display: flex;
    align-items: center;
    gap: 8px;
  }
  summary,
  .row {
    justify-content: space-between;
  }
  summary {
    font-weight: 600;
  }
  small,
  .row {
    font-weight: 400;
    color: #b6c1d1;
    font-size: 13px;
  }
  .row {
    margin-top: 6px;
  }
  strong {
    font-weight: 500;
    color: #edf0f6;
    white-space: nowrap;
  }
  i {
    width: 8px;
    height: 8px;
    border-radius: 100%;
  }
  p {
    font-size: 12px;
    line-height: 1.55;
    color: #acb7c7;
    margin-top: 9px;
  }
  .warn {
    color: var(--gold);
  }
</style>
