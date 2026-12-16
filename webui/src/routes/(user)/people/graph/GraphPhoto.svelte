<script lang="ts">
  import FaceRings from '#lib/components/asset-viewer/FaceRings.svelte';
  import { getAssetMediaUrl } from '#lib/utils.ts';
  import { AssetMediaSize, getFaces, type AssetFaceResponseDto } from '@immich/sdk';
  import { onMount } from 'svelte';

  let { id, alt }: { id: string; alt: string } = $props();
  let ready = $state(false);
  let faces = $state.raw<AssetFaceResponseDto[]>([]);

  onMount(() => {
    const controller = new AbortController();
    void getFaces({ id }, { signal: controller.signal })
      .then((data) => (faces = data))
      .catch(() => {
        // 人脸数据不可用时保留普通照片预览。
        faces = [];
      });
    return () => controller.abort();
  });
</script>

<div>
  <img src={getAssetMediaUrl({ id, size: AssetMediaSize.Preview })} {alt} onload={() => (ready = true)} />
  {#if ready}<FaceRings {faces} />{/if}
</div>

<style>
  div {
    position: relative;
    flex: 1;
    min-width: 0;
    display: grid;
    place-items: center;
  }
  img {
    display: block;
    width: 100%;
    min-width: 0;
    max-height: 70dvh;
    object-fit: contain;
  }
  @media (max-width: 640px) {
    div {
      flex: auto;
    }
    div:not(:only-child) img {
      max-height: 32dvh;
    }
  }
</style>
