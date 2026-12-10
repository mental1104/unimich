<script lang="ts">
  import { cleanClass } from '#lib';
  import type { ClassValue } from 'svelte/elements';

  interface Props {
    class?: ClassValue;
    /** 仅 SVG 查看器显式指定透明底色，其他调用保持默认。 */
    variant?: 'default' | 'checkerboard' | 'light' | 'dark';
  }

  let { class: className, variant = 'default' }: Props = $props();
</script>

<div
  class={cleanClass(
    'absolute h-full w-full',
    {
      'bg-gray-300 dark:bg-gray-700': variant === 'default',
      'bg-white': variant === 'light',
      'bg-gray-950': variant === 'dark',
    },
    className,
  )}
  class:checkerboard={variant === 'checkerboard'}
  data-background={variant}
></div>

<style>
  .checkerboard {
    background: conic-gradient(#e5e7eb 25%, #fff 0 50%, #e5e7eb 0 75%, #fff 0) 0 0 / 16px 16px;
  }
</style>
