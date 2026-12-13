<script lang="ts">
  import { getPipelineAncestors, type PipelineNode as Definition, type NodeId } from '#lib/utils/asset-pipeline.ts';
  import { layoutPipeline, nodeHeight, nodeWidth } from '#lib/utils/pipeline-layout.ts';
  import type { Runtime } from '#lib/utils/pipeline-runtime.ts';
  import { QueueName } from '@immich/sdk';
  import { Icon, Tooltip, type IconLike } from '@immich/ui';
  import { mdiFitToScreenOutline, mdiFlagCheckered, mdiGraphOutline, mdiInformationOutline, mdiRestore } from '@mdi/js';
  import { t, type Translations } from 'svelte-i18n';
  import PipelineNode from './PipelineNode.svelte';

  let {
    nodes,
    selected,
    onselect,
  }: {
    nodes: (Definition & { title: string; icon: IconLike; runtime: Runtime; coverageLabel: string; hint: string })[];
    selected?: NodeId;
    onselect: (id: NodeId) => void;
  } = $props();
  let openScope = $state<NodeId>();
  const scopes: Partial<Record<NodeId, { label: Translations; text: Translations }>> = {
    [QueueName.NikonPairing]: { label: 'photo_pairs.scope_label', text: 'photo_pairs.coverage_scope' },
    [QueueName.FacialRecognition]: { label: 'pipeline.face_scope_label', text: 'pipeline.face_scope' },
    [QueueName.DuplicateDetection]: { label: 'pipeline.duplicate_scope_label', text: 'pipeline.duplicate_scope' },
    fingerprints: { label: 'pipeline.fingerprint_scope_label', text: 'pipeline.fingerprint_scope' },
  };
  let percent = $state(false);
  let compact = $state(false);
  const graph = $derived(layoutPipeline(nodes, compact));
  const ancestors = $derived(selected && getPipelineAncestors(selected));
  let width = $state(0);
  let height = $state(0);
  let scale = $state<number>();
  let dx = $state(0);
  let dy = $state(0);
  const fit = $derived(Math.max(0.1, Math.min((width - 32) / graph.width, (height - 32) / graph.height)));
  const zoom = $derived(scale ?? Math.min(1, fit));
  let drag = $state<{ x: number; y: number; id: number }>();
  function reset(value?: number) {
    scale = value;
    dx = 0;
    dy = 0;
  }
  function adjust(factor: number, x = 0, y = 0) {
    const next = Math.max(0.1, Math.min(3, zoom * factor));
    dx = x + ((dx - x) * next) / zoom;
    dy = y + ((dy - y) * next) / zoom;
    scale = next;
  }
  function gestures(el: HTMLElement) {
    function start(event: PointerEvent) {
      if (event.button !== 0 || (event.target as Element).closest('button')) return;
      el.setPointerCapture(event.pointerId);
      drag = { x: event.clientX - dx, y: event.clientY - dy, id: event.pointerId };
    }
    function move(event: PointerEvent) {
      if (drag?.id === event.pointerId) {
        dx = event.clientX - drag.x;
        dy = event.clientY - drag.y;
      }
    }
    function stop() {
      drag = undefined;
    }
    function wheel(event: WheelEvent) {
      if (!event.ctrlKey && !event.metaKey) return;
      event.preventDefault();
      const bounds = el.getBoundingClientRect();
      adjust(
        Math.exp(-event.deltaY * 0.003),
        event.clientX - bounds.left - width / 2,
        event.clientY - bounds.top - height / 2,
      );
    }
    el.addEventListener('pointerdown', start);
    el.addEventListener('pointermove', move);
    el.addEventListener('lostpointercapture', stop);
    el.addEventListener('wheel', wheel, { passive: false });
    return {
      destroy() {
        el.removeEventListener('pointerdown', start);
        el.removeEventListener('pointermove', move);
        el.removeEventListener('lostpointercapture', stop);
        el.removeEventListener('wheel', wheel);
      },
    };
  }
</script>

<div class="flex h-full flex-col">
  <div
    class="flex flex-wrap items-center justify-between gap-2 border-b border-gray-200 px-3 py-2 text-xs dark:border-gray-700"
  >
    <div class="flex flex-wrap items-center gap-3">
      <span class="flex items-center gap-1"
        ><span class="w-5 border-t-[3px] border-violet-500"></span>{$t('pipeline.source')}</span
      >
      {#each ['main', 'parallel', 'branch'] as kind (kind)}
        <span class="flex items-center gap-1"
          ><span
            class={`w-5 border-t-[3px] ${kind === 'main' ? 'border-primary' : kind === 'parallel' ? 'border-teal-600 dark:border-teal-400' : 'border-slate-400'}`}
          ></span>{$t(
            kind === 'main' ? 'pipeline.main' : kind === 'parallel' ? 'pipeline.parallel' : 'pipeline.branch',
          )}</span
        >
      {/each}
      <span class="flex items-center gap-1"
        ><span class="w-5 border-t-2 border-dashed"></span>{$t('pipeline.conditional')}</span
      >
      <span class="flex items-center gap-1"><Icon icon={mdiFlagCheckered} size="15" />{$t('pipeline.end')}</span>
    </div>
    <div class="ms-auto flex flex-wrap items-center justify-end gap-1">
      {#if nodes.some((node) => node.runtime.coverage)}
        <div
          class="me-2 flex rounded-lg bg-gray-100 p-0.5 dark:bg-gray-800"
          role="group"
          aria-label={$t('pipeline.progress_display')}
        >
          {#each [false, true] as mode (mode)}
            <button type="button" class="mode" aria-pressed={percent === mode} onclick={() => (percent = mode)}
              >{$t(mode ? 'pipeline.percent' : 'pipeline.quantity')}</button
            >
          {/each}
        </div>
      {/if}
      <button type="button" aria-label={$t('pipeline.zoom_out')} onclick={() => adjust(0.8)}>−</button>
      <span class="w-10 text-center tabular-nums">{Math.round(zoom * 100)}%</span>
      <button type="button" aria-label={$t('pipeline.zoom_in')} onclick={() => adjust(1.25)}>+</button>
      <button
        type="button"
        title={$t('pipeline.layout')}
        aria-label={$t('pipeline.layout')}
        aria-pressed={compact}
        onclick={() => {
          compact = !compact;
          reset();
        }}><Icon icon={mdiGraphOutline} size="18" /></button
      >
      <button type="button" title={$t('pipeline.fit')} aria-label={$t('pipeline.fit')} onclick={() => reset(fit)}
        ><Icon icon={mdiFitToScreenOutline} size="18" /></button
      >
      <button
        type="button"
        title={$t('pipeline.reset')}
        aria-label={$t('pipeline.reset')}
        onclick={() => {
          compact = false;
          reset();
        }}><Icon icon={mdiRestore} size="18" /></button
      >
    </div>
  </div>
  <div
    use:gestures
    bind:clientWidth={width}
    bind:clientHeight={height}
    role="region"
    aria-label={$t('pipeline.canvas')}
    class="canvas relative min-h-0 flex-1 touch-none overflow-clip bg-slate-50 select-none dark:bg-immich-dark-bg"
    class:cursor-grab={!drag}
    class:cursor-grabbing={drag !== undefined}
  >
    <div
      class="absolute origin-top-left"
      style={`width:${graph.width}px;height:${graph.height}px;transform:translate(${(width - graph.width * zoom) / 2 + dx}px,${(height - graph.height * zoom) / 2 + dy}px) scale(${zoom})`}
    >
      <svg class="pointer-events-none absolute inset-0 size-full" aria-hidden="true">
        <defs
          ><marker
            id="pipeline-arrow"
            viewBox="0 0 10 10"
            refX="8"
            refY="5"
            markerWidth="5"
            markerHeight="5"
            orient="auto"><path d="M0 0 L10 5 L0 10Z" fill="currentColor" /></marker
          ></defs
        >
        {#each graph.paths as edge (edge.from + '-' + edge.to)}
          {const highlighted = $derived(ancestors?.has(edge.to) && ancestors.has(edge.from))}
          <path
            d={edge.d}
            fill="none"
            stroke="currentColor"
            stroke-width={highlighted ? 4 : edge.kind === 'main' ? 3 : 2.5}
            stroke-dasharray={edge.conditional ? '6 4' : undefined}
            marker-end="url(#pipeline-arrow)"
            class={edge.kind === 'source'
              ? 'text-violet-500'
              : edge.kind === 'main'
                ? 'text-primary'
                : edge.kind === 'parallel'
                  ? 'text-teal-600 dark:text-teal-400'
                  : 'text-slate-400'}
            opacity={selected && !highlighted ? 0.45 : 1}
          />
        {/each}
      </svg>
      {#each nodes as node (node.queue)}
        {const scope = $derived(scopes[node.queue])}
        {const pos = $derived(graph.positions.get(node.queue)!)}
        <div class="absolute" style={`left:${pos.x}px;top:${pos.y}px;width:${nodeWidth}px;height:${nodeHeight}px`}>
          <PipelineNode
            {percent}
            hasScopeHint={!!scope}
            title={node.title}
            icon={node.icon}
            runtime={node.runtime}
            hint={node.hint}
            coverageLabel={node.coverageLabel}
            selected={selected === node.queue}
            terminal={graph.paths.every((edge) => edge.from !== node.queue)}
            onclick={() => onselect(node.queue)}
          />
          {#if scope}
            <Tooltip
              text={$t(scope.text)}
              open={openScope === node.queue}
              onOpenChange={(open) => {
                if (open) openScope = node.queue;
                else if (openScope === node.queue) openScope = undefined;
              }}
            >
              {#snippet child({ props })}
                <button
                  {...props}
                  type="button"
                  aria-label={$t(scope.label)}
                  onclick={() => (openScope = node.queue)}
                  class="absolute inset-e-9 top-2 grid size-7 cursor-help place-items-center rounded-full text-primary hover:bg-subtle focus-visible:outline-2"
                >
                  <Icon icon={mdiInformationOutline} size="18" />
                </button>
              {/snippet}
            </Tooltip>
          {/if}
        </div>
      {/each}
    </div>
  </div>
</div>

<style>
  .canvas {
    background-image: radial-gradient(color-mix(in srgb, currentColor 13%, transparent) 1px, transparent 1px);
    background-size: 18px 18px;
  }
  button {
    display: grid;
    place-items: center;
    width: 2rem;
    height: 2rem;
    border-radius: 0.5rem;
    font-size: 1rem;
  }
  button:hover,
  button[aria-pressed='true'] {
    background: color-mix(in srgb, currentColor 10%, transparent);
  }
  button.mode {
    width: auto;
    height: 1.75rem;
    padding-inline: 0.65rem;
    font-size: 0.8125rem;
  }
  button.mode[aria-pressed='true'] {
    background: var(--color-immich-primary);
    color: white;
  }
</style>
