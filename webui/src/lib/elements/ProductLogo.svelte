<script lang="ts">
  import { productName } from '#lib/brand.ts';
  import type { Logo } from '@immich/ui';
  import type { ComponentProps } from 'svelte';

  /** 自有 U 形相片框标志；沿用现有尺寸/变体接口，不修改上游购买页的商标。 */
  type Props = Pick<ComponentProps<typeof Logo>, 'variant' | 'size' | 'class'>;
  let { variant = 'inline', size = 'medium', class: className = '' }: Props = $props();
  /** 与上游布局尺寸相同，导航折叠和登录页不会因替换图形改变空间占用。 */
  const heights: Record<NonNullable<Props['size']>, string> = {
    tiny: 'h-8', small: 'h-10', medium: 'h-12', large: 'h-16', giant: 'h-24', landing: 'h-64',
  };
</script>

<span class="inline-flex items-center gap-3 {className}" aria-label={productName}>
  <img src="/icon.svg" alt="" aria-hidden="true" draggable="false" class="{heights[size]} aspect-square shrink-0" />
  {#if variant !== 'icon'}
    <span class="text-2xl font-semibold tracking-tight text-primary">{productName}</span>
  {/if}
</span>
