<script lang="ts">
  import { authManager } from '#lib/managers/auth-manager.svelte.ts';
  import { eventManager } from '#lib/managers/event-manager.svelte.ts';
  import { queryClient } from '#lib/queries/client.ts';
  import { saveCropVersion } from '#lib/queries/crop-version.query.ts';
  import { versionFocusQuery } from '#lib/queries/version-focus.query.ts';
  import { locale } from '#lib/stores/preferences.store.ts';
  import { getAssetMediaUrl } from '#lib/utils.ts';
  import { getDimensions } from '#lib/utils/asset-utils.ts';
  import { getNaturalSize, scaleToFit, type Point } from '#lib/utils/container-utils.ts';
  import { matchesAspect, samplePreview, validHistogram, type PhotoExif } from '#lib/utils/photo-review.ts';
  import { projectFocus } from '#lib/utils/version-geometry.ts';
  import {
    AssetEditAction,
    AssetMediaSize,
    getFaces,
    type AssetFaceResponseDto,
    type AssetResponseDto,
  } from '@immich/sdk';
  import { Icon, toastManager } from '@immich/ui';
  import { mdiClose, mdiCrop, mdiCrosshairs, mdiGrid, mdiInformationOutline, mdiRestore } from '@mdi/js';
  import { createQuery } from '@tanstack/svelte-query';
  import { onMount, type Snippet } from 'svelte';
  import { t } from 'svelte-i18n';
  import PortraitReadout from './PortraitReadout.svelte';
  import {
    alignCrop,
    analysisMarkers,
    cameraMarkers,
    compositionFields,
    contrastCenter,
    cutsSubject,
    diagonal,
    exposureSeconds,
    faceMarkers,
    fullFrame,
    guides,
    inFrame,
    minScale,
    panCrop,
    projectPoint,
    sourcePoint,
    type CompositionAnalysis,
    type Crop,
    type Marker,
    type Rule,
  } from './composition-geometry.ts';
  import { portraitFrame, portraitPoints, type SubjectPoint } from './portrait-geometry.ts';
  import { measurePortraitPoint, type PortraitMeasure, type PortraitRule } from './portrait-ranking.ts';

  interface Props {
    readOnly?: boolean;
    asset: AssetResponseDto;
    analysis?: CompositionAnalysis;
    ranked?: { rule: PortraitRule; measure?: PortraitMeasure };
    manual?: Point;
    onpoint?: (point: Point | null) => void;
    message?: string;
    feedback?: Snippet;
    busy?: boolean;
    ondetails?: () => void;
    onclose: () => void;
  }
  let {
    asset,
    readOnly = false,
    analysis,
    ranked,
    manual,
    onpoint,
    onclose,
    ondetails,
    message,
    feedback,
    busy = false,
  }: Props = $props();

  let dialog: HTMLDialogElement;
  let width = $state(0);
  let height = $state(0);
  const src = $derived(getAssetMediaUrl({ id: asset.id, cacheKey: asset.thumbhash, size: AssetMediaSize.Preview }));
  const permitted = $derived(
    authManager.authenticated &&
      !authManager.isSharedLink &&
      asset.ownerId === authManager.user.id &&
      asset.hasMetadata,
  );
  const exif: PhotoExif | undefined = $derived(permitted ? asset.exifInfo : undefined);
  const cameraFields = $derived(compositionFields(exif ?? {}, $t, $locale));
  const histogram = $derived(!asset.isEdited && validHistogram(exif?.histogram) ? exif?.histogram : undefined);
  const clipped = $derived(histogram ? histogram.lumaBins[255] / histogram.pixelCount : 0);
  const seconds = $derived(exposureSeconds(exif?.exposureTime));
  const rules: Rule[] = ['thirds', 'center', 'golden'];
  let chosenRule = $state<Rule>();
  let show = $state(true);
  let showFocus = $state(true);
  let showCenter = $state(true);
  let showPose = $state(false);
  let crop = $state.raw<Crop>(fullFrame);
  let selected = $state<string>();
  let correction = $derived(inFrame(manual) ? manual : undefined);
  let preview = $state.raw<{ src: string; width: number; height: number; contrast?: Marker }>();
  let failed = $state(false);
  let faces = $state.raw<AssetFaceResponseDto[]>([]);
  const frame = $derived(preview?.src === src ? preview : undefined);
  const size = $derived(frame ? scaleToFit(frame, { width, height }) : { width: 0, height: 0 });
  const mismatch = $derived(!!(analysis && frame && !matchesAspect(analysis, frame)));
  const detected = $derived(frame ? analysisMarkers(analysis, frame) : []);
  const mapping = createQuery(
    () => versionFocusQuery(asset, permitted, true, true),
    () => queryClient,
  );
  const mapped = $derived(permitted && frame && mapping.data ? projectFocus(mapping.data, frame) : undefined);
  const camera = $derived.by((): Marker[] => {
    if (!mapped) return frame ? cameraMarkers(exif, frame, asset.isEdited) : [];
    return [
      ...mapped.boxes.map(({ x, y, width, height, subject }): Marker => ({
        x,
        y,
        kind: mapped.estimated ? 'estimated' : subject ? 'subject' : 'focus',
        box: width ? { x: x - width / 2, y: y - height / 2, width, height } : undefined,
      })),
      ...mapped.points.map(({ x, y }): Marker => ({ x, y, kind: 'estimated' })),
    ];
  });
  const af = $derived(camera.filter((p) => p.kind !== 'subject'));
  const center = $derived(detected.find((p) => p.kind === 'saliency') ?? frame?.contrast);
  const candidates = $derived.by(() => {
    if (!frame) return [];
    const raw = detected.filter((p) => p.kind !== 'saliency');
    if (raw.length === 0 && !asset.isEdited) raw.push(...faceMarkers(faces, frame));
    const points: SubjectPoint[] = portraitPoints(raw, analysis?.topic === 'snow');
    // 优先真实主体和机身记录，视觉重心在多对焦点相机上也便于切换。
    const firstCamera = camera[0];
    if (firstCamera) points.push(firstCamera);
    if (center) points.push(center);
    points.push(...camera.slice(1));
    const chosen = correction ?? mapped?.manual;
    if (chosen) points.unshift({ kind: 'manual', x: chosen.x, y: chosen.y });
    const counts: Partial<Record<Marker['kind'], number>> = {};
    return points.map((p) => {
      const order = (counts[p.kind] ?? 0) + 1;
      counts[p.kind] = order;
      const n = points.some((other) => other !== p && other.kind === p.kind) ? ' ' + order : '';
      return {
        ...p,
        key: p.kind + order,
        name:
          p.kind === 'manual' && !correction ? $t('version_picker.inherited') : $t(`composition_review.${p.kind}`) + n,
      };
    });
  });
  const initial = $derived(mismatch ? undefined : ranked?.measure);
  const rankedPoint = $derived(
    initial &&
      candidates.find((p) => p.kind === initial.point.kind && p.x === initial.point.x && p.y === initial.point.y),
  );
  const active = $derived(candidates.find((p) => p.key === selected) ?? rankedPoint ?? candidates[0]);
  const lineRule = $derived(
    initial && initial.axes !== 'xy' && (initial.axes !== 'y' || active?.kind === 'eyes') ? ranked?.rule : undefined,
  );
  const rule = $derived(chosenRule ?? initial?.grid ?? 'thirds');
  const metric = $derived(chosenRule ?? lineRule ?? rule);
  const subject = $derived(active?.portrait);
  const composition = $derived(subject && portraitFrame(subject, crop));
  const pose = $derived(subject?.pose.map((p) => ({ ...projectPoint(p, crop), kind: p.kind })) ?? []);
  const projected = $derived(active && projectPoint(active, crop));
  // 初始取景沿用列表的测量和画幅。裁切后按相同的规则重算，不把贴线误作贴交点。
  const measure = $derived(
    active && projected && frame
      ? rankedPoint === active && !chosenRule && crop.scale === 1
        ? initial
        : measurePortraitPoint({ kind: active.kind, ...projected }, metric, initial && analysis ? analysis : frame)
      : undefined,
  );
  const target = $derived(measure?.target);
  const distance = $derived(measure?.distance ?? 0);
  const lines = $derived(guides(rule));
  const verticals = $derived(measure?.axes === 'y' ? [] : lines);
  const horizontals = $derived(measure?.axes === 'x' ? [] : measure?.axes === 'y' ? [lines[0]] : lines);
  const nearestAf = $derived.by(() => {
    if (!frame || !active || af.length === 0) return;
    let nearest = af[0];
    for (const mark of af) {
      if (diagonal(active, mark, frame) < diagonal(active, nearest, frame)) nearest = mark;
    }
    return nearest;
  });
  const cropped = $derived(crop.scale < 1);
  const portrait = $derived(
    active && (subject || active.kind === 'eye' || (active.kind === 'manual' && analysis?.topic === 'portrait')),
  );
  const peak = $derived(active?.kind === 'peak' || (active?.kind === 'manual' && analysis?.topic === 'snow'));
  const percent = (v: number) => Number((v * 100).toFixed(1)) + '%';
  const css = (v: number) => v * 100 + '%';
  function offset(delta: number, axis: 'x' | 'y') {
    if (Math.abs(delta) < 0.0005) return $t('portrait_readout.aligned');
    const direction = axis === 'x' ? (delta < 0 ? 'left' : 'right') : delta < 0 ? 'above' : 'below';
    return $t(`portrait_readout.${direction}`, { values: { value: percent(Math.abs(delta)) } });
  }
  const signed = (v: number) => (v >= 0.0005 ? '+' : '') + percent(v);
  const text = (p: Point) => percent(p.x) + '  ·  ' + percent(p.y);
  const guidance = $derived.by(() => {
    if (!ranked || !target || !projected || !active) return;
    const dx = target.x - projected.x;
    const dy = target.y - projected.y;
    const moves: string[] = [];
    if (Math.abs(dx) >= 0.0005) {
      moves.push(
        $t(dx < 0 ? 'portrait_sort.move_left' : 'portrait_sort.move_right', {
          values: { percent: percent(Math.abs(dx)) },
        }),
      );
    }
    if (Math.abs(dy) >= 0.0005) {
      moves.push(
        $t(dy < 0 ? 'portrait_sort.move_up' : 'portrait_sort.move_down', {
          values: { percent: percent(Math.abs(dy)) },
        }),
      );
    }
    return moves.length > 0
      ? $t('portrait_sort.reframe', { values: { point: active.name, move: moves.join($t('portrait_sort.move_join')) } })
      : $t('portrait_sort.aligned', { values: { point: active.name } });
  });

  // 避免把查看器底下的翻片或退出快捷键一起触发。
  onMount(() => {
    dialog.showModal();
    const stop = (event: KeyboardEvent) => {
      if (
        event.type === 'keydown' &&
        event.target instanceof HTMLButtonElement &&
        event.target.classList.contains('photo')
      )
        nudge(event);
      event.stopPropagation();
    };
    // 清除手动点会移除焦点所在按钮，事件目标可能短暂回到 body。
    const escape = (event: KeyboardEvent) => {
      if (event.key !== 'Escape' || !dialog.open || event.isComposing) return;
      event.preventDefault();
      event.stopImmediatePropagation();
      if (!event.repeat) onclose();
    };
    addEventListener('keydown', escape, true);
    dialog.addEventListener('keydown', stop);
    dialog.addEventListener('keyup', stop);
    return () => {
      removeEventListener('keydown', escape, true);
      dialog.removeEventListener('keydown', stop);
      dialog.removeEventListener('keyup', stop);
      dialog.close();
    };
  });

  $effect(() => {
    const current = src;
    failed = false;
    selected = undefined;
    crop = fullFrame;
    preview = undefined;
    const image = new Image();
    const loaded = () => {
      const size = getNaturalSize(image);
      let contrast: Marker | undefined;
      try {
        const sample = analysisMarkers(analysis, size).some((p) => p.kind === 'saliency')
          ? undefined
          : samplePreview(image, size);
        if (sample) contrast = contrastCenter(sample);
      } catch {
        // 预览不能读像素时，仍可按画幅手动选点。
      }
      preview = { src: current, ...size, contrast };
    };
    const fail = () => {
      failed = true;
    };
    image.addEventListener('load', loaded);
    image.addEventListener('error', fail);
    image.src = current;
    return () => {
      image.removeEventListener('load', loaded);
      image.removeEventListener('error', fail);
      image.removeAttribute('src');
    };
  });

  $effect(() => {
    faces = [];
    if (!frame || !permitted || asset.isEdited || detected.some((p) => p.kind !== 'saliency')) return;
    const controller = new AbortController();
    void getFaces({ id: asset.id }, { signal: controller.signal })
      .then((result) => {
        if (!controller.signal.aborted) faces = result;
      })
      .catch(() => {
        /* 无人脸权限时保留手动选点。 */
      });
    return () => controller.abort();
  });

  function pick(key: string) {
    selected = key;
    crop = fullFrame;
    show = true;
  }
  function correct(point?: Point) {
    if (busy) return;
    correction = point;
    selected = point ? 'manual1' : undefined;
    if (!point) crop = fullFrame;
    show = true;
    onpoint?.(point ?? null);
  }
  let saving = $state(false);
  async function saveFrame() {
    if (readOnly || saving || !cropped || !permitted || asset.isEdited || !asset.exifInfo) return;
    const { width, height } = getDimensions(asset.exifInfo);
    if (!width || !height) return;
    const x = Math.round(width * crop.x),
      y = Math.round(height * crop.y);
    const id = asset.id;
    saving = true;
    try {
      const childId = await saveCropVersion(asset, [
        {
          action: AssetEditAction.Crop,
          parameters: {
            x,
            y,
            width: Math.min(width - x, Math.round(width * crop.scale)),
            height: Math.min(height - y, Math.round(height * crop.scale)),
          },
        },
      ]);
      onclose();
      eventManager.emit('AssetEditsApplied', id, childId);
      toastManager.primary($t('crop_version_saved'));
    } catch {
      toastManager.danger($t('editor_edits_applied_error'));
    } finally {
      saving = false;
    }
  }

  function align() {
    if (active && target) crop = alignCrop(active, target, measure?.axes);
    show = true;
  }

  let drag: { id: number; x: number; y: number; start: Crop; moved: boolean } | undefined;
  function start(event: PointerEvent & { currentTarget: HTMLButtonElement }) {
    if (!event.isPrimary || event.button !== 0) return;
    event.currentTarget.setPointerCapture(event.pointerId);
    drag = { id: event.pointerId, x: event.clientX, y: event.clientY, start: crop, moved: false };
  }
  function move(event: PointerEvent) {
    if (drag?.id !== event.pointerId || !active) return;
    const dx = event.clientX - drag.x;
    const dy = event.clientY - drag.y;
    if (!drag.moved && Math.hypot(dx, dy) < 4) return;
    drag.moved = true;
    const { x, y, scale } = drag.start;
    crop = panCrop({ x: x - (dx * scale) / size.width, y: y - (dy * scale) / size.height, scale }, active);
  }
  function end(event: PointerEvent & { currentTarget: HTMLButtonElement }) {
    if (drag?.id !== event.pointerId) return;
    const moved = drag.moved;
    drag = undefined;
    if (moved) return;
    const rect = event.currentTarget.getBoundingClientRect();
    const point = { x: (event.clientX - rect.left) / rect.width, y: (event.clientY - rect.top) / rect.height };
    if (inFrame(point)) correct(sourcePoint(point, crop));
  }
  function nudge(event: KeyboardEvent) {
    const dx = Number(event.key === 'ArrowRight') - Number(event.key === 'ArrowLeft');
    const dy = Number(event.key === 'ArrowDown') - Number(event.key === 'ArrowUp');
    if (!dx && !dy) return;
    event.preventDefault();
    const { x, y } = projected ?? { x: 0.5, y: 0.5 };
    const clamp = (n: number) => Math.max(0, Math.min(1, n));
    const step = event.shiftKey ? 0.001 : 0.01;
    correct(sourcePoint({ x: clamp(x + dx * step), y: clamp(y + dy * step) }, crop));
  }
</script>

{#snippet region(point: Marker, camera = false)}
  {#if point.box}
    <span
      class="box"
      class:camera
      style:left={css((point.box.x - crop.x) / crop.scale)}
      style:top={css((point.box.y - crop.y) / crop.scale)}
      style:width={css(point.box.width / crop.scale)}
      style:height={css(point.box.height / crop.scale)}
    ></span>
  {/if}
{/snippet}

<dialog
  bind:this={dialog}
  data-testid="composition-review"
  aria-label={$t('composition_review.title')}
  oncancel={(event) => {
    event.preventDefault();
    onclose();
  }}
>
  <header>
    <Icon icon={mdiGrid} size="22" />
    <h2>{$t('composition_review.title')}</h2>
    <span>{asset.originalFileName}</span>
    {#if ondetails}
      <button type="button" data-testid="composition-details" onclick={ondetails}>
        <Icon icon={mdiInformationOutline} size="20" />{$t('info')}
      </button>
    {/if}
    <button type="button" aria-label={$t('close')} onclick={onclose}><Icon icon={mdiClose} size="22" /></button>
  </header>
  <div class="review">
    <div class="viewer">
      <div class="strip" role="group" aria-label={$t('composition_review.points')}>
        {#each candidates as point (point.key)}
          <button
            type="button"
            aria-pressed={active === point}
            onclick={() => pick(point.key)}
            data-testid={'composition-' + point.key}>{point.name}</button
          >
          {#if point.kind === 'manual' && correction}
            <button
              type="button"
              disabled={busy}
              onclick={() => correct()}
              aria-label={$t('composition_review.clear')}
              title={$t('composition_review.clear')}
              data-testid="composition-clear"><Icon icon={mdiRestore} size="17" /></button
            >
          {/if}
        {/each}
      </div>
      <div class="stage" bind:clientWidth={width} bind:clientHeight={height}>
        {#if frame}
          <button
            class="photo"
            aria-busy={busy}
            type="button"
            data-testid="composition-photo"
            style:width={size.width + 'px'}
            style:height={size.height + 'px'}
            aria-label={$t('composition_review.place')}
            onpointerdown={start}
            onpointermove={move}
            onpointerup={end}
            onlostpointercapture={() => {
              drag = undefined;
            }}
            onclick={(e) => {
              if (e.detail === 0) correct(sourcePoint(projected ?? { x: 0.5, y: 0.5 }, crop));
            }}
          >
            <img
              {src}
              alt={asset.originalFileName}
              draggable="false"
              style:width={css(1 / crop.scale)}
              style:height={css(1 / crop.scale)}
              style:left={css(-crop.x / crop.scale)}
              style:top={css(-crop.y / crop.scale)}
            />
            {#if show}
              <span class="overlay" aria-hidden="true">
                <svg width="100%" height="100%" class="grid-lines">
                  {#each horizontals as line (line)}
                    <line y1={css(line)} y2={css(line)} x1="0" x2="100%" />
                  {/each}
                  {#each verticals as line (line)}
                    <line x1={css(line)} x2={css(line)} y1="0" y2="100%" />
                    {#each horizontals as cross (cross)}
                      <circle
                        cx={css(line)}
                        cy={css(cross)}
                        r="3"
                        fill={target && target.x === line && target.y === cross ? 'var(--gold)' : 'white'}
                      />
                    {/each}
                  {/each}
                  {#if projected && target}
                    <line
                      x1={css(projected.x)}
                      y1={css(projected.y)}
                      x2={css(target.x)}
                      y2={css(target.y)}
                      class="measure"
                    />
                  {/if}
                </svg>
                {#if showFocus}
                  {#each af as mark, i (i)}
                    {const xy = $derived(projectPoint(mark, crop))}
                    {@render region(mark, true)}
                    <span
                      class="reticle"
                      class:estimated={mark.kind === 'estimated'}
                      style:left={css(xy.x)}
                      style:top={css(xy.y)}
                    ></span>
                  {/each}
                {/if}
                {#if center && showCenter}
                  {const xy = $derived(projectPoint(center, crop))}
                  <span class="diamond" style:left={css(xy.x)} style:top={css(xy.y)}></span>
                {/if}
                {#if subject}
                  {#if composition?.anchor && active.kind !== composition.anchor.kind}
                    {const overall = $derived(projectPoint(composition.anchor, crop))}
                    {@render region(composition.anchor)}
                    <span class="body-mark" style:left={css(overall.x)} style:top={css(overall.y)}></span>
                  {/if}
                  {#if subject.eyes && active.kind !== 'eyes' && active.kind !== 'eye'}
                    {const mid = $derived(projectPoint(subject.eyes, crop))}
                    <span class="eye-mark" style:left={css(mid.x)} style:top={css(mid.y)}></span>
                  {/if}
                  {#if showPose && pose.length > 0}
                    <svg width="100%" height="100%" class="grid-lines pose">
                      {#each pose as joint, i (joint.kind)}
                        {#if i > 0}
                          <line x1={css(pose[i - 1].x)} y1={css(pose[i - 1].y)} x2={css(joint.x)} y2={css(joint.y)} />
                        {/if}
                        <circle cx={css(joint.x)} cy={css(joint.y)} r="4" />
                        <text
                          x={css(joint.x)}
                          y={css(joint.y)}
                          dx={joint.x > 0.72 ? -10 : 10}
                          dy="4"
                          text-anchor={joint.x > 0.72 ? 'end' : 'start'}>{$t(`composition_review.${joint.kind}`)}</text
                        >
                      {/each}
                    </svg>
                  {/if}
                {/if}
                {#if projected && active}
                  {@render region(active)}
                  <span class="anchor" style:left={css(projected.x)} style:top={css(projected.y)}></span>
                {/if}
              </span>
            {/if}
          </button>
        {:else if failed}
          <p role="alert">{$t('composition_review.error')}</p>
        {:else}
          <p role="status">{$t('loading')}</p>
        {/if}
      </div>
      <div class="toolbar" role="group" aria-label={$t('composition_review.reference')}>
        {#if lineRule}
          <button
            type="button"
            aria-pressed={metric === lineRule}
            data-testid={'composition-' + lineRule}
            onclick={() => {
              chosenRule = undefined;
              show = true;
            }}>{$t(`portrait_sort.rules.${lineRule}`)}</button
          >
        {/if}
        {#each rules as option (option)}
          <button
            type="button"
            aria-pressed={option === metric}
            data-testid={'composition-' + option}
            onclick={() => {
              chosenRule = option;
              show = true;
            }}>{ranked ? $t(`portrait_sort.rules.${option}`) : $t(`composition_review.${option}`)}</button
          >
        {/each}
        <label><input type="checkbox" bind:checked={show} />{$t('composition_review.guides')}</label>
        {#if pose.length > 0}
          <label
            ><input
              type="checkbox"
              checked={showPose && show}
              onchange={(e) => {
                showPose = e.currentTarget.checked;
                show = true;
              }}
              data-testid="composition-pose"
            />{$t('portrait_readout.pose')}</label
          >
        {/if}
      </div>
      <p class="hint">{$t(cropped ? 'composition_review.drag' : 'composition_review.place')}</p>
    </div>
    <aside>
      {#if message}<p role="status" class="warn">{message}</p>{/if}
      {#if mismatch}<p role="status" class="warn">{$t('composition_review.mismatch')}</p>{/if}
      {#if ranked && frame && !initial && !mismatch}
        <p role="status" class="warn">{$t('portrait_sort.unranked_hint')}</p>
      {/if}
      {#if projected && active && target && frame}
        {#if initial && guidance}
          <section class="tips" aria-live="polite" data-testid="composition-ranked">
            <h3>
              {$t(`portrait_sort.rules.${metric}`)}
              <strong class="value">{$t('portrait_sort.deviation', { values: { percent: percent(distance) } })}</strong>
            </h3>
            <p>{guidance}</p>
          </section>
        {/if}
        <section aria-live="polite" data-testid="composition-measure">
          <h3>
            <span class="gold"></span>{active.name}
            {#if active.confidence !== undefined}
              <small>{$t('composition_review.confidence', { values: { percent: percent(active.confidence) } })}</small>
            {/if}
          </h3>
          <div class="offsets" data-testid="composition-offsets">
            {#if measure?.axes !== 'y'}<strong>{offset(projected.x - target.x, 'x')}</strong>{/if}
            {#if measure?.axes !== 'x'}<strong>{offset(projected.y - target.y, 'y')}</strong>{/if}
          </div>
          <details data-testid="composition-coordinates">
            <summary>{$t('composition_review.position')}<span>{text(projected)}</span></summary>
            <dl>
              {#if measure?.axes === 'x' || measure?.axes === 'y'}
                <dt>{$t(measure.axes === 'x' ? 'portrait_sort.guide_x' : 'portrait_sort.guide_y')}</dt>
                <dd>{percent(target[measure.axes])}</dd>
                <dt>{$t(measure.axes === 'x' ? 'portrait_sort.width_delta' : 'portrait_sort.height_delta')}</dt>
              {:else}
                <dt>{$t('composition_review.intersect')}</dt>
                <dd>{text(target)}</dd>
                <dt>{$t('composition_review.offset')}</dt>
                <dd class="value">{signed(projected.x - target.x)} · {signed(projected.y - target.y)}</dd>
                <dt>{$t('composition_review.distance')}</dt>
              {/if}
              <dd>{percent(distance)}</dd>
            </dl>
            {#if measure?.axes === 'xy'}<p>{$t('composition_review.axes')}</p>{/if}
          </details>
        </section>
        <section>
          <h3>
            <Icon icon={mdiCrop} size="17" />{$t('composition_review.crop')}
            <small>{$t('composition_review.retained', { values: { percent: percent(crop.scale ** 2) } })}</small>
          </h3>
          <div class="actions">
            <button class="primary" type="button" data-testid="composition-align" onclick={align}
              ><Icon icon={mdiCrosshairs} size="17" />{$t('composition_review.align')}</button
            >
            <button
              type="button"
              disabled={!cropped}
              data-testid="composition-reset"
              onclick={() => {
                crop = fullFrame;
              }}>{$t('composition_review.original')}</button
            >
          </div>
          <input
            type="range"
            min={minScale}
            max="1"
            step="0.001"
            value={crop.scale}
            aria-label={$t('composition_review.crop')}
            oninput={(event) => {
              const scale = event.currentTarget.valueAsNumber;
              crop = panCrop({ x: active.x - projected.x * scale, y: active.y - projected.y * scale, scale }, active);
            }}
          />
          {#if !readOnly && cropped && permitted && !asset.isEdited && !asset.livePhotoVideoId && exif?.exifImageWidth && exif.exifImageHeight}
            <button type="button" class="primary" data-testid="composition-save" disabled={saving} onclick={saveFrame}
              >{$t(saving ? 'version_picker.saving' : 'crop_as_version')}</button
            >
          {:else if cropped}
            <p>{$t('composition_review.crop_hint')}</p>
          {/if}
          {#if crop.scale === minScale && distance > 0.0005}
            <p class="warn">{$t('composition_review.crop_limit')}</p>
          {/if}
          {#if cropped && cutsSubject(crop, candidates)}
            <p class="warn">{$t('composition_review.crop_warning')}</p>
          {/if}
        </section>
        {#if subject && composition && measure?.axes === 'xy'}
          <section data-testid="composition-portrait-summary">
            <PortraitReadout {subject} {composition} {crop} {center} {rule} />
          </section>
        {/if}
        <section class="overlays">
          <h3>{$t('composition_review.overlay')}</h3>
          {#if mapped?.estimated && nearestAf}<p>{$t('version_picker.estimate')}</p>{/if}
          {#if nearestAf}
            <label class="af">
              <input type="checkbox" bind:checked={showFocus} disabled={!show} />
              {$t(nearestAf.kind === 'estimated' ? 'composition_review.estimated' : 'composition_review.nearest_af')}
              <strong
                >{inFrame(projectPoint(nearestAf, crop))
                  ? percent(diagonal(active, nearestAf, frame) / crop.scale)
                  : $t('composition_review.outside')}</strong
              >
            </label>
          {:else}
            <p>
              {$t(
                mapped?.outside
                  ? 'version_picker.outside'
                  : asset.isEdited && !mapped
                    ? 'photo_review.edited'
                    : 'composition_review.no_focus',
              )}
            </p>
          {/if}
          {#if center}
            <label class="balance">
              <input type="checkbox" bind:checked={showCenter} disabled={!show} />
              {$t(center.kind === 'saliency' ? 'composition_review.saliency' : 'composition_review.contrast')}
              <strong
                >{inFrame(projectPoint(center, crop))
                  ? percent(diagonal(active, center, frame) / crop.scale)
                  : $t('composition_review.outside')}</strong
              >
            </label>
          {/if}
          {#if nearestAf || center}
            <details>
              <summary>{$t('details')}</summary>
              <p>{$t('composition_review.compare_hint')}</p>
              {#if nearestAf}<p>{$t('composition_review.focus_note')}</p>{/if}
              {#if center}<p>
                  {$t(
                    center.kind === 'saliency'
                      ? 'composition_review.saliency_note'
                      : 'composition_review.contrast_note',
                  )}
                </p>{/if}
            </details>
          {/if}
        </section>
      {/if}
      {#if feedback}
        <section>{@render feedback()}</section>
      {/if}
      {#if cameraFields.length > 0}
        <section class="fold">
          <details>
            <summary>{$t('photo_review.settings')}</summary>
            <dl>
              {#each cameraFields as [label, value] (label)}
                <dt>{label}</dt>
                <dd>{value}</dd>
              {/each}
            </dl>
          </details>
        </section>
      {/if}
      {#if frame}
        <section class="tips fold">
          <details>
            <summary>{$t('composition_review.tip')}</summary>
            <p>
              {$t(
                peak
                  ? 'composition_review.peak_tip'
                  : subject && composition
                    ? `portrait_readout.tip_${composition.scale}`
                    : portrait
                      ? 'composition_review.portrait_tip'
                      : 'composition_review.general_tip',
              )}
            </p>
            {#if portrait && seconds && seconds >= 1 / 100 && exif?.exposureTime && exif.iso && exif.iso > 0 && Number.isFinite(exif.iso)}
              <p>{$t('composition_review.slow_tip', { values: { time: exif.exposureTime } })}</p>
            {:else if portrait && exif?.fNumber && exif.fNumber > 0 && exif.fNumber <= 2.8}
              <p>{$t('composition_review.depth_tip', { values: { aperture: exif.fNumber } })}</p>
            {:else if peak && (exif?.whiteBalance || exif?.capture?.wbMode || exif?.capture?.temperatureK)}
              <p>{$t('composition_review.snow_tip')}</p>
            {/if}
            {#if clipped >= 0.001}
              <p>{$t('composition_review.highlights', { values: { percent: percent(clipped) } })}</p>
            {/if}
          </details>
        </section>
      {/if}
    </aside>
  </div>
</dialog>

<style>
  dialog {
    --gold: #ffe08d;
    --border: #303743;
    --mint: #87f1c6;
    --blue: #8bd7ff;
    position: fixed;
    inset: 0;
    margin: 0;
    border: 0;
    padding: 0;
    width: 100%;
    max-width: none;
    height: 100dvh;
    max-height: none;
    overflow: hidden;
    background: #0e1117;
    color: #edf0f6;
    color-scheme: dark;
    font-size: 14px;
    font-variant-numeric: tabular-nums;
    text-align: start;
  }
  dialog[open] {
    display: flex;
    flex-direction: column;
  }
  dialog::backdrop {
    background: #0e1117;
  }
  header,
  h3,
  .toolbar,
  label,
  .strip,
  .actions,
  button {
    display: flex;
    align-items: center;
    gap: 8px;
  }
  header {
    padding: calc(8px + env(safe-area-inset-top)) 18px 8px;
    border-bottom: 1px solid var(--border);
    background: #181d25;
    flex-shrink: 0;
  }
  h2,
  h3 {
    font-weight: 600;
  }
  h2 {
    font-size: 17px;
    white-space: nowrap;
  }
  header span {
    margin-inline-start: 8px;
    white-space: nowrap;
    text-overflow: ellipsis;
    overflow: hidden;
    color: #a5afbf;
    font-size: 13px;
  }
  header span + button,
  h3 small,
  strong {
    margin-inline-start: auto;
  }
  button {
    border: 0;
    background: transparent;
    flex-shrink: 0;
    border-radius: 8px;
    padding: 8px 12px;
    justify-content: center;
    min-height: 38px;
    color: #d3dae5;
    cursor: pointer;
  }
  button:focus-visible,
  input:focus-visible {
    outline: 2px solid var(--gold);
    outline-offset: 2px;
  }
  button:not(.photo):enabled:hover {
    background: #363e4b;
  }
  button:disabled {
    opacity: 0.5;
    cursor: default;
  }
  button[aria-pressed='true'] {
    background: #2c3441;
    color: white;
    font-weight: 600;
  }
  .review {
    flex: 1;
    min-height: 0;
    display: grid;
    grid-template-columns: minmax(0, 1fr) clamp(304px, 25vw, 352px);
  }
  .viewer {
    display: grid;
    grid-template-rows: auto minmax(0, 1fr) auto auto;
    min-height: 0;
    min-width: 0;
    padding: 8px 16px 12px;
  }
  .strip {
    justify-content: safe center;
    overflow: auto;
    min-width: 0;
    scrollbar-width: thin;
    padding: 2px 3px 10px;
  }
  .strip button {
    border: 1px solid transparent;
    font-size: 13px;
    color: #b4bfcd;
    border-radius: 24px;
  }
  .strip button[aria-pressed='true'] {
    color: var(--gold);
    background: #372f22;
    border-color: #897442;
  }
  .stage {
    display: grid;
    place-items: center;
    min-width: 0;
    min-height: 0;
    grid-template: minmax(0, 1fr) / minmax(0, 1fr);
  }
  .photo {
    position: relative;
    display: block;
    min-height: 0;
    border-radius: 2px;
    overflow: hidden;
    padding: 0;
    touch-action: none;
    cursor: crosshair;
    user-select: none;
  }
  .photo[aria-busy='true'] {
    cursor: progress;
  }
  .photo img,
  .overlay,
  .grid-lines,
  .overlay span {
    pointer-events: none;
    position: absolute;
  }
  .photo img {
    max-width: none;
    max-height: none;
  }
  .overlay,
  .grid-lines {
    inset: 0;
  }
  .overlay {
    filter: drop-shadow(0 1px 1px #000a);
  }
  .grid-lines line {
    stroke: white;
    stroke-opacity: 0.7;
  }
  .grid-lines .measure {
    stroke: var(--gold);
    stroke-width: 2;
    stroke-dasharray: 4 4;
    stroke-opacity: 1;
  }
  .box {
    border: 1px dashed var(--gold);
  }
  .box.camera {
    border: 2px solid var(--mint);
  }
  .body-mark,
  .eye-mark {
    transform: translate(-50%, -50%);
    width: 11px;
    height: 11px;
    border-radius: 50%;
    background: var(--gold);
    border: 1.5px solid #12151e;
  }
  .eye-mark {
    width: 15px;
    height: 7px;
    border-radius: 5px;
    background: #e1b7ff;
  }
  .pose line {
    stroke: var(--mint);
    stroke-width: 2;
    stroke-dasharray: 4 3;
  }
  .pose circle,
  .pose text {
    fill: var(--mint);
    stroke: #12151e;
    stroke-width: 2;
    paint-order: stroke;
    font-size: 12px;
    font-weight: 600;
  }
  .anchor,
  .diamond,
  .reticle {
    transform: translate(-50%, -50%);
  }
  .anchor {
    border: 2px solid var(--gold);
    border-radius: 50%;
    width: 23px;
    height: 23px;
    display: grid;
    place-items: center;
  }
  .anchor::after,
  .gold {
    content: '';
    width: 7px;
    height: 7px;
    background: var(--gold);
    border-radius: 50%;
  }
  .diamond {
    border: 2px solid var(--blue);
    width: 12px;
    height: 12px;
    transform: translate(-50%, -50%) rotate(45deg);
  }
  .reticle {
    width: 10px;
    height: 10px;
    background:
      linear-gradient(var(--mint), var(--mint)) center/2px 100% no-repeat,
      linear-gradient(var(--mint), var(--mint)) center/100% 2px no-repeat;
  }
  .reticle.estimated {
    width: 18px;
    height: 18px;
    background: none;
    border: 2px dashed var(--mint);
    border-radius: 50%;
  }
  .toolbar {
    justify-content: center;
    gap: 4px;
    padding-top: 12px;
    flex-wrap: wrap;
  }
  .toolbar label {
    margin-inline-start: 8px;
  }
  label,
  input {
    cursor: pointer;
  }
  input {
    accent-color: var(--gold);
  }
  input[type='checkbox'] {
    width: 15px;
    height: 15px;
  }
  input[type='range'] {
    display: block;
    width: 100%;
    height: 30px;
    margin: 6px 0;
  }
  aside {
    min-width: 0;
    overflow: auto;
    overscroll-behavior: contain;
    padding: 0 20px calc(14px + env(safe-area-inset-bottom));
    background: #181d25;
    border-inline-start: 1px solid var(--border);
  }
  section {
    padding: 16px 0;
  }
  section + section {
    border-top: 1px solid var(--border);
  }
  h3 {
    font-size: 15px;
    margin-bottom: 10px;
  }
  h3 small {
    font-weight: 400;
    color: #b6c1d1;
  }
  dl {
    display: grid;
    grid-template-columns: auto minmax(0, 1fr);
    gap: 6px;
    font-size: 13px;
  }
  dt {
    color: #b4bfcd;
  }
  dd {
    text-align: end;
    overflow-wrap: anywhere;
  }
  .value,
  .warn {
    color: var(--gold);
  }
  p {
    font-size: 12px;
    line-height: 1.6;
    color: #acb7c7;
    margin-top: 8px;
  }
  .hint {
    text-align: center;
    margin: 4px 0 0;
  }

  .offsets {
    display: flex;
    gap: 8px;
    margin-bottom: 8px;
  }
  .offsets strong {
    flex: 1;
    padding: 9px 4px;
    text-align: center;
    color: var(--gold);
    background: #10151c;
    border-radius: 8px;
    font-size: 16px;
    font-weight: 600;
  }
  .fold {
    padding-block: 4px;
  }
  aside :global(summary) {
    display: flex;
    align-items: center;
    gap: 8px;
    cursor: pointer;
    list-style: none;
    color: #c6cfdd;
    font-size: 13px;
    min-height: 34px;
  }
  aside :global(summary::-webkit-details-marker) {
    display: none;
  }
  aside :global(summary)::after {
    content: '';
    width: 6px;
    height: 6px;
    border-inline-end: 1.5px solid;
    border-bottom: 1.5px solid;
    transform: rotate(-45deg);
    margin-inline-start: auto;
    margin-inline-end: 4px;
  }
  aside :global(details[open] > summary)::after {
    transform: rotate(45deg);
  }
  aside :global(summary:hover) {
    color: white;
  }
  summary span {
    margin-inline-start: auto;
  }
  summary:has(span)::after {
    margin-inline-start: 2px;
  }
  details dl {
    padding: 8px 0;
  }
  .overlays details {
    margin-top: 6px;
  }
  .overlays {
    padding-bottom: 6px;
  }
  .actions button {
    flex: 1;
    font-size: 13px;
    border: 1px solid #475364;
  }
  .actions .primary {
    background: var(--gold);
    color: #241b08;
    border: 0;
    font-weight: 600;
  }
  .actions .primary:enabled:hover {
    background: #ffe9ad;
  }
  .af {
    margin-top: 10px;
    color: var(--mint);
  }
  .balance {
    color: var(--blue);
    margin-top: 12px;
  }
  .af input {
    accent-color: var(--mint);
  }
  .balance input {
    accent-color: var(--blue);
  }
  .tips p {
    font-size: 13px;
    color: #d4dce8;
  }
  @media (max-width: 820px) and (orientation: portrait), (max-width: 640px) {
    header {
      padding-inline: 10px;
    }
    header span {
      margin: 0;
    }
    .review {
      grid-template-columns: minmax(0, 1fr);
      grid-template-rows: min(49dvh, 560px) minmax(0, 1fr);
    }
    .viewer {
      padding: 6px 8px;
    }
    .toolbar {
      gap: 1px;
      padding-top: 6px;
      font-size: 12px;
    }
    .toolbar button {
      padding-inline: 7px;
      min-height: 34px;
    }
    .toolbar label {
      margin-inline-start: 6px;
      gap: 4px;
    }
    .strip {
      padding-bottom: 6px;
    }
    .strip button {
      min-height: 34px;
      padding: 5px 10px;
    }
    aside {
      border: 0;
      border-top: 1px solid var(--border);
      padding-inline: 16px;
    }
    section {
      padding: 12px 0;
    }
  }
  @media (max-height: 560px) and (orientation: landscape) {
    header {
      padding: 2px 8px;
    }
    .viewer {
      padding: 4px 8px;
    }
    .hint {
      display: none;
    }
    .toolbar,
    .strip {
      padding-block: 2px;
      font-size: 12px;
      gap: 3px;
    }
    .toolbar button,
    .strip button {
      min-height: 32px;
      padding: 4px 7px;
    }
  }
</style>
