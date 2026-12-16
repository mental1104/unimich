<script lang="ts">
  import { isIgnoredPerson } from '#lib/queries/people-preferences.ts';
  import type { AssetFaceResponseDto } from '@immich/sdk';

  let { faces }: { faces: AssetFaceResponseDto[] } = $props();
  const visible = $derived(
    faces.filter(
      (f) =>
        !f.person?.isHidden &&
        (!f.person || !isIgnoredPerson(f.person.id)) &&
        f.imageWidth > 0 &&
        f.imageHeight > 0 &&
        f.boundingBoxX2 > f.boundingBoxX1 &&
        f.boundingBoxY2 > f.boundingBoxY1,
    ),
  );
</script>

{#if visible.length}
  <svg
    aria-hidden="true"
    viewBox={'0 0 ' + visible[0].imageWidth + ' ' + visible[0].imageHeight}
    preserveAspectRatio="xMidYMid meet"
  >
    {#each visible as face (face.id)}
      <ellipse
        data-testid="person-face-ring"
        cx={(face.boundingBoxX1 + face.boundingBoxX2) / 2}
        cy={(face.boundingBoxY1 + face.boundingBoxY2) / 2}
        rx={(face.boundingBoxX2 - face.boundingBoxX1) * 0.59}
        ry={(face.boundingBoxY2 - face.boundingBoxY1) * 0.59}
        vector-effect="non-scaling-stroke"
      />
    {/each}
  </svg>
{/if}

<style>
  svg {
    position: absolute;
    inset: 0;
    width: 100%;
    height: 100%;
    pointer-events: none;
    fill: none;
    stroke: #ffda65;
    stroke-width: 2.5px;
    filter: drop-shadow(0 1px 2px #000c);
    animation: fade 450ms 2s forwards;
  }
  @keyframes fade {
    to {
      opacity: 0;
    }
  }
  @media (prefers-reduced-motion: reduce) {
    svg {
      animation-duration: 1ms;
    }
  }
</style>
