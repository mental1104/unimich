import { Route } from '#lib/route.ts';
import { factory } from '#test/common/factories.ts';
import { expect, test } from '#test/medium/fixtures.ts';
import { AssetTypeEnum } from '@immich/sdk';
import type { Locator, Page } from '@playwright/test';
import { readFileSync } from 'node:fs';

// FFmpeg testsrc2 生成的公开合成帧，不含私人媒体或相机元数据。
const video = readFileSync('test/medium/fixtures/panorama.mp4');
const audioOnly = readFileSync('test/medium/fixtures/panorama-audio-only.mp4');
const playlist = readFileSync('test/medium/fixtures/panorama-hls.m3u8');
const segment = readFileSync('test/medium/fixtures/panorama-hls-0.bin');
const longPlaylist = playlist
  .toString()
  .replace(
    '#EXT-X-ENDLIST',
    () => '#EXT-X-DISCONTINUITY\n#EXTINF:3.000000,\npanorama-hls-0.bin\n'.repeat(3) + '#EXT-X-ENDLIST',
  );

/** @param page 当前浏览器页面。@param canvas 真实渲染画布。@returns 彩色像素比例，排除空白或纯黑纹理。 */
async function colorfulPixels(page: Page, canvas: Locator): Promise<number> {
  const screenshot = await canvas.screenshot();
  return page.evaluate(
    async (bytes) => {
      const bitmap = await createImageBitmap(new Blob([Uint8Array.from(bytes)], { type: 'image/png' }));
      const sample = document.createElement('canvas');
      sample.width = bitmap.width;
      sample.height = bitmap.height;
      const context = sample.getContext('2d')!;
      context.drawImage(bitmap, 0, 0);
      bitmap.close();
      const pixels = context.getImageData(0, 0, sample.width, sample.height).data;
      let colorful = 0;
      for (let index = 0; index < pixels.length; index += 4) {
        const channels = [pixels[index], pixels[index + 1], pixels[index + 2]];
        if (Math.max(...channels) - Math.min(...channels) > 60) colorful++;
      }
      return colorful / (sample.width * sample.height);
    },
    [...screenshot],
  );
}

/** 在生产 Web 构建中验证真实视频纹理、默认入口及显示切换。 */
test.describe('panorama video', () => {
  /** 使用合成视频接管播放与原片请求，避免接触真实图库。 */
  test.beforeEach(async ({ page, api }) => {
    api.on({
      getForkLocalizedNames: () => ({ json: [] }),
      playAssetVideo: () => ({ body: video, contentType: 'video/mp4' }),
      downloadAsset: () => ({ body: video, contentType: 'video/mp4' }),
    });
    await page.addInitScript(() => {
      // about:blank 等不透明来源不可访问存储；只对应用页面关闭旁路查询。
      if (location.protocol.startsWith('http')) {
        localStorage.setItem('immich.scene-stacks', 'false');
      }
    });
  });

  /** 原始 INSV 的打开、封面和页面刷新不触发拼接；只有播放点击发出 POST，随后只读轮询。 */
  test('prepares raw INSV only after an explicit play click', async ({ page, data, api }) => {
    await page.addInitScript(() => {
      const append = MediaSource.prototype.addSourceBuffer;
      MediaSource.prototype.addSourceBuffer = new Proxy(append, {
        /** @param target 浏览器原方法。@param receiver 当前 MediaSource。@param args 媒体类型。@returns 原始缓冲。 */
        apply(target, receiver, args) {
          document.documentElement.dataset.panoramaHlsEngine = 'mse';
          return Reflect.apply(target, receiver, args);
        },
      });
    });
    const asset = factory.asset({ type: AssetTypeEnum.Video, originalFileName: 'raw.insv', exifInfo: {} });
    let starts = 0,
      polls = 0,
      mediaReads = 0;
    await page.route('**/api/fork/insta360-preview/**', async (route) => {
      if (route.request().url().endsWith('/master.m3u8')) {
        mediaReads++;
        await route.fulfill({ body: playlist, contentType: 'application/vnd.apple.mpegurl' });
      } else if (route.request().url().endsWith('.bin')) {
        mediaReads++;
        await route.fulfill({ body: segment, contentType: 'video/mp2t' });
      } else {
        const start = route.request().method() === 'POST';
        if (start) starts++;
        else polls++;
        await route.fulfill({ json: { state: start ? 'processing' : 'ready', complete: !start } });
      }
    });
    data.addAssets(asset);
    await page.goto(Route.viewAsset({ id: asset.id }));
    await expect(page.getByRole('button', { name: 'play', exact: true })).toBeVisible();
    await expect(page.locator('.psv-canvas')).toHaveCount(0);
    expect(starts).toBe(0);
    expect(polls).toBe(0);
    expect(mediaReads).toBe(0);
    await page.getByRole('button', { name: 'play', exact: true }).click();
    await expect(page.getByText('panorama_preparing_stream', { exact: true })).toBeVisible();
    await expect(page.locator('.psv-canvas')).toBeVisible();
    await expect(page.locator('.psv-video-time')).toContainText('0:03');
    await expect(page.locator('html')).toHaveAttribute('data-panorama-hls-engine', 'mse');
    expect(starts).toBe(1);
    expect(polls).toBe(1);
    expect(mediaReads).toBeGreaterThan(0);
    expect(api.playAssetVideo).not.toHaveBeenCalled();
  });

  /** 原生帧回调存在但不触发时，必须仍显示实际像素并随视频时间更新，不能只验证解码进度。 */
  test('updates panorama pixels when native video frame callbacks stop', async ({ page, data }) => {
    const asset = factory.asset({ type: AssetTypeEnum.Video, originalFileName: 'frame-callback.insv', exifInfo: {} });
    await page.addInitScript((id) => {
      if (location.pathname !== `/photos/${id}`) return;
      /** @returns 模拟仅声明支持、却没有派发的视频呈现回调。 */
      HTMLVideoElement.prototype.requestVideoFrameCallback = () => 1;
      /** 丢失的回调没有实际资源需要取消。 */
      HTMLVideoElement.prototype.cancelVideoFrameCallback = () => {};
    }, asset.id);
    await page.route('**/api/fork/insta360-preview/**', async (route) => {
      const url = route.request().url();
      if (url.endsWith('/master.m3u8')) {
        // 重复公开合成片段并声明时间戳断点，留出十二秒窗口检查实际画面变化。
        await route.fulfill({ body: longPlaylist, contentType: 'application/vnd.apple.mpegurl' });
      } else if (url.endsWith('.bin')) {
        await route.fulfill({ body: segment, contentType: 'video/mp2t' });
      } else {
        await route.fulfill({ json: { state: 'ready', complete: true } });
      }
    });
    data.addAssets(asset);
    await page.goto(Route.viewAsset({ id: asset.id }));
    await page.getByRole('button', { name: 'play', exact: true }).click();
    const canvas = page.locator('.psv-canvas');
    await expect(canvas).toBeVisible();
    await expect.poll(() => colorfulPixels(page, canvas)).toBeGreaterThan(0.05);
    const firstFrame = await canvas.screenshot();
    await expect(page.locator('.psv-video-time')).toContainText(/0:0[1-9]/);
    await expect
      .poll(async () => {
        const currentFrame = await canvas.screenshot();
        return currentFrame.equals(firstFrame);
      })
      .toBe(false);
  });

  for (const failure of ['unavailable', 'creation'] as const) {
    /** 上下文完全不可用及探测后实际创建失败，都要保留播放、真实像素和暂停拖拽。 */
    test(`uses a software perspective viewport when WebGL is ${failure}`, async ({ page, data, logger }) => {
      const asset = factory.asset({ type: AssetTypeEnum.Video, originalFileName: 'no-webgl.insv', exifInfo: {} });
      await page.addInitScript(
        ({ id, failure }) => {
          if (location.pathname !== `/photos/${id}`) return;
          const getContext = HTMLCanvasElement.prototype.getContext;
          HTMLCanvasElement.prototype.getContext = new Proxy(getContext, {
            /** @param target 浏览器上下文创建器。@param receiver 对应画布。@param args 上下文类型及属性。@returns 仅拒绝图形上下文，保留 Canvas 2D。 */
            apply(target, receiver, args) {
              // 能力探测只传类型，Three.js 实际创建时还传入上下文属性。
              if ((args[0] === 'webgl2' || args[0] === 'webgl') && (failure === 'unavailable' || args[1] !== undefined))
                return null;
              return Reflect.apply(target, receiver, args);
            },
          });
        },
        { id: asset.id, failure },
      );
      let starts = 0;
      await page.route('**/api/fork/insta360-preview/**', async (route) => {
        const url = route.request().url();
        if (url.endsWith('/master.m3u8'))
          await route.fulfill({ body: longPlaylist, contentType: 'application/vnd.apple.mpegurl' });
        else if (url.endsWith('.bin')) await route.fulfill({ body: segment, contentType: 'video/mp2t' });
        else {
          if (route.request().method() === 'POST') starts++;
          await route.fulfill({ json: { state: 'ready', complete: true } });
        }
      });
      data.addAssets(asset);
      await page.goto(Route.viewAsset({ id: asset.id }));
      await expect(page.getByRole('button', { name: 'play', exact: true })).toBeVisible();
      expect(starts).toBe(0);
      await page.getByRole('button', { name: 'play', exact: true }).click();
      await expect(page.getByText('panorama_compatibility_mode', { exact: true })).toBeVisible();
      const canvas = page.locator('.panorama-software-canvas');
      await expect(canvas).toBeVisible();
      await expect.poll(() => colorfulPixels(page, canvas)).toBeGreaterThan(0.05);
      await expect(page.locator('.panorama-software-time')).toContainText(/0:0[1-9]/);
      await page.getByRole('button', { name: 'pause', exact: true }).click();
      const firstFrame = await canvas.screenshot(),
        box = (await canvas.boundingBox())!;
      await page.mouse.move(box.x + box.width * 0.25, box.y + box.height * 0.4);
      await page.mouse.down();
      await page.mouse.move(box.x + box.width * 0.25 + 200, box.y + box.height * 0.4 + 40, { steps: 20 });
      await page.mouse.up();
      await expect
        .poll(async () => {
          const frame = await canvas.screenshot();
          return frame.equals(firstFrame);
        })
        .toBe(false);
      expect(starts).toBe(1);
      if (failure === 'creation') expect(logger.error).toHaveBeenCalledWith(/Error creating WebGL context/);
    });
  }

  for (const software of [false, true]) {
    /** 元数据先于真实画面尺寸时仍须等到解码数据；两条渲染路径都不能提前报加载失败。 */
    test(`waits for dimensions after early metadata (software=${software})`, async ({ page, data }) => {
      const asset = factory.asset({ type: AssetTypeEnum.Video, originalFileName: 'early-metadata.insv', exifInfo: {} });
      await page.addInitScript(
        ({ id, software }) => {
          if (location.pathname !== `/photos/${id}`) return;
          for (const name of ['videoWidth', 'videoHeight']) {
            const getter = Object.getOwnPropertyDescriptor(HTMLVideoElement.prototype, name)!.get!;
            Object.defineProperty(HTMLVideoElement.prototype, name, {
              /** @returns 首帧前模拟 Safari 尚未公布尺寸，解码后转交真实属性。 */
              get(this: HTMLVideoElement) {
                if (this.readyState === 1) {
                  document.documentElement.dataset.panoramaEarlyMetadata = 'true';
                  return 0;
                }
                return Number(getter.call(this));
              },
              configurable: true,
            });
          }
          if (software) {
            const getContext = HTMLCanvasElement.prototype.getContext;
            HTMLCanvasElement.prototype.getContext = new Proxy(getContext, {
              /** @param target 原方法。@param receiver 当前画布。@param args 上下文类型。@returns 只保留真实 Canvas 2D。 */
              apply(target, receiver, args) {
                return args[0] === 'webgl2' || args[0] === 'webgl' ? null : Reflect.apply(target, receiver, args);
              },
            });
          }
        },
        { id: asset.id, software },
      );
      await page.route('**/api/fork/insta360-preview/**', async (route) => {
        if (route.request().url().endsWith('/master.m3u8'))
          await route.fulfill({ body: longPlaylist, contentType: 'application/vnd.apple.mpegurl' });
        else if (route.request().url().endsWith('.bin'))
          await route.fulfill({ body: segment, contentType: 'video/mp2t' });
        else await route.fulfill({ json: { state: 'ready', complete: true } });
      });
      data.addAssets(asset);
      await page.goto(Route.viewAsset({ id: asset.id }));
      await page.getByRole('button', { name: 'play', exact: true }).click();
      const canvas = page.locator(software ? '.panorama-software-canvas' : '.psv-canvas');
      await expect.poll(() => colorfulPixels(page, canvas)).toBeGreaterThan(0.05);
      await expect(page.locator('html')).toHaveAttribute('data-panorama-early-metadata', 'true');
      await expect(page.locator('video.panorama-video-source')).toHaveCount(1);
      await page.goto(Route.photos());
      await expect(page.locator('video.panorama-video-source')).toHaveCount(0);
    });
  }

  /** iPhone 可拒绝异步准备后的有声播放；必须接住 Promise 并使用真实静音播放恢复。 */
  test('recovers when the browser rejects unmuted automatic playback', async ({ page, data }) => {
    const asset = factory.asset({ type: AssetTypeEnum.Video, originalFileName: 'gesture-policy.insv', exifInfo: {} });
    await page.addInitScript((id) => {
      if (location.pathname !== `/photos/${id}`) return;
      const play = HTMLMediaElement.prototype.play;
      HTMLMediaElement.prototype.play = new Proxy(play, {
        /** @param target 原生播放。@param receiver 当前媒体。@param args 原始参数。@returns 只拒绝有声播放，静音转交真实解码器。 */
        apply(target, receiver: HTMLMediaElement, args) {
          if (!receiver.muted) {
            document.documentElement.dataset.panoramaMutedRetry = 'true';
            return Promise.reject(new DOMException('User interaction required', 'NotAllowedError'));
          }
          return Reflect.apply(target, receiver, args);
        },
      });
    }, asset.id);
    await page.route('**/api/fork/insta360-preview/**', async (route) => {
      if (route.request().url().endsWith('/master.m3u8'))
        await route.fulfill({ body: longPlaylist, contentType: 'application/vnd.apple.mpegurl' });
      else if (route.request().url().endsWith('.bin'))
        await route.fulfill({ body: segment, contentType: 'video/mp2t' });
      else await route.fulfill({ json: { state: 'ready', complete: true } });
    });
    data.addAssets(asset);
    await page.goto(Route.viewAsset({ id: asset.id }));
    await page.getByRole('button', { name: 'play', exact: true }).click();
    await expect(page.locator('html')).toHaveAttribute('data-panorama-muted-retry', 'true');
    const media = page.locator('video.panorama-video-source');
    await expect
      .poll(() => media.evaluate((video: HTMLVideoElement) => video.muted && video.currentTime > 0.1))
      .toBe(true);
    await expect.poll(() => colorfulPixels(page, page.locator('.psv-canvas'))).toBeGreaterThan(0.05);
    // 静音只用于跨过异步起播限制；点击原有音量控件后必须继续带声播放。
    const beforeUnmute = await media.evaluate((video: HTMLVideoElement) => video.currentTime);
    await page.locator('.psv-video-volume-button').click();
    await expect
      .poll(() =>
        media.evaluate(
          (video: HTMLVideoElement, previousTime: number) =>
            !video.muted && video.volume > 0 && !video.paused && video.currentTime > previousTime + 0.1,
          beforeUnmute,
        ),
      )
      .toBe(true);
  });

  /** Safari 的系统 HLS 可用时直接加载清单，Chromium 的既有 MSE 路径另有回归覆盖。 */
  test('selects native HLS when the Apple browser supports it', async ({ page, data }) => {
    const nativeSupported = await page.evaluate(
      () => !!document.createElement('video').canPlayType('application/vnd.apple.mpegurl'),
    );
    test.skip(!nativeSupported, 'This engine build has no native HLS decoder');
    const asset = factory.asset({ type: AssetTypeEnum.Video, originalFileName: 'native-hls.insv', exifInfo: {} });
    await page.addInitScript((id) => {
      if (location.pathname !== `/photos/${id}`) return;
      Object.defineProperty(navigator, 'vendor', { get: () => 'Apple Computer, Inc.' });
    }, asset.id);
    await page.route('**/api/fork/insta360-preview/**', async (route) => {
      if (route.request().url().endsWith('/master.m3u8'))
        await route.fulfill({ body: longPlaylist, contentType: 'application/vnd.apple.mpegurl' });
      else if (route.request().url().endsWith('.bin'))
        await route.fulfill({ body: segment, contentType: 'video/mp2t' });
      else await route.fulfill({ json: { state: 'ready', complete: true } });
    });
    data.addAssets(asset);
    await page.goto(Route.viewAsset({ id: asset.id }));
    await page.getByRole('button', { name: 'play', exact: true }).click();
    const media = page.locator('video.panorama-video-source');
    await expect(media).toHaveAttribute('src', /master\.m3u8$/);
    await expect
      .poll(() => media.evaluate((video: HTMLVideoElement) => video.videoWidth > 0 && video.currentTime > 0.1))
      .toBe(true);
  });

  /** 容量忙碌后由当前点击自动等待，不要求再次点击。 */
  test('automatically waits for a busy renderer after one play click', async ({ page, data, logger }) => {
    const asset = factory.asset({ type: AssetTypeEnum.Video, originalFileName: 'waiting.insv', exifInfo: {} });
    let starts = 0;
    await page.route('**/api/fork/insta360-preview/**', async (route) => {
      const url = route.request().url();
      if (url.endsWith('/master.m3u8'))
        await route.fulfill({ body: playlist, contentType: 'application/vnd.apple.mpegurl' });
      else if (url.endsWith('.bin')) await route.fulfill({ body: segment, contentType: 'video/mp2t' });
      else {
        starts++;
        await route.fulfill(
          starts === 1 ? { status: 503, json: { message: 'busy' } } : { json: { state: 'ready', complete: true } },
        );
      }
    });
    data.addAssets(asset);
    await page.goto(Route.viewAsset({ id: asset.id }));
    expect(starts).toBe(0);
    await page.getByRole('button', { name: 'play', exact: true }).click();
    await expect(page.getByText('panorama_waiting_stream', { exact: true })).toBeVisible();
    await expect(page.locator('.psv-canvas')).toBeVisible();
    expect(starts).toBe(2);
    await expect(page.getByRole('alert')).toHaveCount(0);
    expect(logger.error).toHaveBeenCalledWith(/503/);
  });

  for (const software of [false, true]) {
    /** WebGL 和软件两条路径都按真实播放时钟续订；暂停与离开后不再发生成请求。 */
    test(`requests demand windows only while playing (software=${software})`, async ({ page, data }) => {
      const asset = factory.asset({ type: AssetTypeEnum.Video, originalFileName: 'demand.insv', exifInfo: {} });
      if (software)
        await page.addInitScript((id) => {
          if (location.pathname !== `/photos/${id}`) return;
          const original = HTMLCanvasElement.prototype.getContext;
          HTMLCanvasElement.prototype.getContext = new Proxy(original, {
            /** @param target 原方法。@param receiver 当前画布。@param args 上下文类型。@returns 保留实际 2D 渲染。 */
            apply(target, receiver, args) {
              return args[0] === 'webgl2' || args[0] === 'webgl' ? null : Reflect.apply(target, receiver, args);
            },
          });
        }, asset.id);
      const positions: number[] = [];
      await page.route('**/api/fork/insta360-preview/**', async (route) => {
        const url = route.request().url();
        if (url.endsWith('/master.m3u8'))
          await route.fulfill({ body: longPlaylist, contentType: 'application/vnd.apple.mpegurl' });
        else if (url.endsWith('.bin')) await route.fulfill({ body: segment, contentType: 'video/mp2t' });
        else {
          if (route.request().method() === 'POST') positions.push(route.request().postDataJSON().positionSeconds);
          await route.fulfill({ json: { state: 'ready', complete: false } });
        }
      });
      data.addAssets(asset);
      await page.goto(Route.viewAsset({ id: asset.id }));
      expect(positions).toHaveLength(0);
      await page.getByRole('button', { name: 'play', exact: true }).click();
      await expect.poll(() => positions.some((seconds) => seconds > 0)).toBe(true);
      if (software) await page.getByRole('button', { name: 'pause', exact: true }).click();
      else await page.locator('.psv-video-play-button').click();
      const paused = positions.length;
      await page.waitForTimeout(2300);
      expect(positions).toHaveLength(paused);
      await page.goto(Route.photos());
      await page.waitForTimeout(2300);
      expect(positions).toHaveLength(paused);
    });
  }

  /** 非容量错误仍保留显式重试，不自动切回单路鱼眼。 */
  test('retries a failed INSV preparation without falling back to raw playback', async ({
    page,
    data,
    api,
    logger,
  }) => {
    const asset = factory.asset({ type: AssetTypeEnum.Video, originalFileName: 'raw.insv', exifInfo: {} });
    let starts = 0;
    await page.route('**/api/fork/insta360-preview/**', async (route) => {
      if (route.request().url().endsWith('/master.m3u8'))
        await route.fulfill({ body: playlist, contentType: 'application/vnd.apple.mpegurl' });
      else if (route.request().url().endsWith('.bin'))
        await route.fulfill({ body: segment, contentType: 'video/mp2t' });
      else {
        starts++;
        await route.fulfill(
          starts === 1 ? { status: 500, json: { message: 'failed' } } : { json: { state: 'ready', complete: true } },
        );
      }
    });
    data.addAssets(asset);
    await page.goto(Route.viewAsset({ id: asset.id }));
    await page.getByRole('button', { name: 'play', exact: true }).click();
    await expect(page.getByRole('alert')).toContainText('errors.unable_to_play_video');
    await expect(page.locator('.psv-canvas')).toHaveCount(0);
    await page.getByRole('button', { name: 'play', exact: true }).click();
    await expect(page.locator('.psv-canvas')).toBeVisible();
    expect(starts).toBe(2);
    expect(api.playAssetVideo).not.toHaveBeenCalled();
    expect(logger.error).toHaveBeenCalledWith(/500/);
  });

  for (const realtimeTranscoding of [true, false]) {
    test(`plays the paired original only on Live Photo hover with realtimeTranscoding=${realtimeTranscoding}`, async ({
      page,
      data,
      api,
      app,
    }) => {
      data.serverFeatures.realtimeTranscoding = realtimeTranscoding;
      const motion = factory.asset({ type: AssetTypeEnum.Video });
      const photo = factory.asset({ livePhotoVideoId: motion.id });
      data.addAssets(photo);
      await page.goto(Route.photos());
      const tile = app.timeline.thumbnail(photo);
      await expect(tile).toBeVisible();
      expect(api.downloadAsset.calls).toHaveLength(0);
      await tile.hover();
      const player = tile.locator('video');
      await expect(player).toHaveAttribute(
        'src',
        new RegExp('/assets/' + motion.id + String.raw`/original\?.*edited=false`),
      );
      await expect.poll(() => player.evaluate((element: HTMLVideoElement) => element.videoWidth)).toBeGreaterThan(0);
      expect(api.downloadAsset).toHaveBeenCalledWith({ params: expect.objectContaining({ id: motion.id }) });
      expect(api.playAssetVideo).not.toHaveBeenCalled();
      await page.mouse.move(0, 0);
      await expect(player).toHaveCount(0);
    });
  }

  test('tracks captions through seeking and silent gaps', async ({ page, data, context }) => {
    const asset = factory.asset({ ownerId: data.user.id, type: AssetTypeEnum.Video, originalFileName: 'regular.mp4' });
    data.addAssets(asset);
    // Chromium 需要 Range 响应才能对合成视频执行真实跳转。
    await context.route('**/api/assets/' + asset.id + '/original**', (route) => {
      const start = Number(
        route
          .request()
          .headers()
          .range?.match(/bytes=(\d+)-/)?.[1] ?? 0,
      );
      return route.fulfill({
        status: 206,
        contentType: 'video/mp4',
        body: video.subarray(start),
        headers: {
          'Accept-Ranges': 'bytes',
          'Content-Range': 'bytes ' + start + '-' + (video.length - 1) + '/' + video.length,
        },
      });
    });
    await context.route('**/api/fork/assets/' + asset.id + '/captions', (route) =>
      route.fulfill({
        json: [
          { ordinal: 1, startMs: 100, endMs: 900, text: '第一句' },
          { ordinal: 2, startMs: 1500, endMs: 2600, text: '第二句' },
        ],
      }),
    );
    await page.goto(Route.viewAsset({ id: asset.id }));
    const player = page.locator('video[slot="media"]');
    await expect(page.getByRole('button', { name: 'media_chrome.captions' })).toHaveAttribute('aria-pressed', 'true');
    for (const [time, expected] of [
      [1.7, '第二句'],
      [1.2, ''],
      [0.3, '第一句'],
    ] as const) {
      await player.evaluate((el: HTMLVideoElement, seconds) => {
        el.pause();
        el.currentTime = seconds;
      }, time);
      await expect
        .poll(() =>
          player.evaluate(
            (el: HTMLVideoElement) => (el.textTracks[0].activeCues?.[0] as VTTCue | undefined)?.text ?? '',
          ),
        )
        .toBe(expected);
    }
  });

  /** 大视频详情直接请求未编辑原片，悬浮仍走预览接口。 */
  test('uses original video by default in details and preview on hover', async ({ page, data, api, app }) => {
    const asset = factory.asset({
      ownerId: data.user.id,
      type: AssetTypeEnum.Video,
      originalFileName: 'regular.mp4',
      originalMimeType: 'video/mp4',
      exifInfo: { fileSizeInByte: 1024 ** 3 },
    });
    data.addAssets(asset);
    await page.goto(Route.viewAsset({ id: asset.id }));
    const player = page.locator('video[slot="media"]');
    await expect(player).toHaveAttribute(
      'src',
      new RegExp('/assets/' + asset.id + String.raw`/original\?.*edited=false`),
    );
    await expect.poll(() => player.evaluate((element: HTMLVideoElement) => element.videoWidth)).toBeGreaterThan(0);
    expect(api.playAssetVideo.calls).toHaveLength(0);

    await page.goto(Route.photos());
    await page.getByRole('group', { name: 'media_type' }).getByRole('button', { name: 'videos', exact: true }).click();
    const originals = api.downloadAsset.calls.length;
    await app.timeline.thumbnail(asset).hover();
    await expect.poll(() => api.playAssetVideo.calls.length).toBeGreaterThan(0);
    expect(api.downloadAsset.calls).toHaveLength(originals);
    expect(api.playAssetVideo).toHaveBeenCalledWith({ params: expect.objectContaining({ id: asset.id }) });
  });

  /** 浏览器只识别到音轨时，应加载原片，避免时间推进但画面黑屏。 */
  test('falls back to the original when the preview has no decodable video track', async ({ page, data, api }) => {
    api.on({ playAssetVideo: () => ({ body: audioOnly, contentType: 'video/mp4' }) });
    const asset = factory.asset({
      type: AssetTypeEnum.Video,
      originalFileName: 'panorama.mp4',
      originalMimeType: 'video/mp4',
      exifInfo: { projectionType: 'EQUIRECTANGULAR' },
    });
    data.addAssets(asset);
    await page.goto(Route.photos());
    await page.evaluate(() => localStorage.setItem('always-load-original-video', 'false'));
    await page.goto(Route.viewAsset({ id: asset.id }));
    await expect(page.locator('.psv-canvas')).toBeVisible();
    await expect(page.locator('.psv-video-bigbutton')).toBeVisible();
    // 音频占位只有一秒，三秒时长证明已切换到含视频的原片。
    expect(api.playAssetVideo).toHaveBeenCalled();
    await expect(page.locator('.psv-video-time')).toContainText('0:03');
    expect(api.downloadAsset).toHaveBeenCalledWith({ params: expect.objectContaining({ id: asset.id }) });
    await page.evaluate(() => localStorage.removeItem('always-load-original-video'));
  });

  /** 已拼接 MP4 默认打开透视视口，暂停后拖动必须改变渲染画面。 */
  test('defaults a matching MP4 to panorama and supports dragging', async ({ page, data }, testInfo) => {
    const asset = factory.asset({
      type: AssetTypeEnum.Video,
      originalFileName: 'panorama.mp4',
      originalMimeType: 'video/mp4',
      exifInfo: { make: 'Arashi Vision', model: 'Insta360 X5', exifImageWidth: 512, exifImageHeight: 256 },
    });
    data.addAssets(asset);
    await page.goto(Route.viewAsset({ id: asset.id }));
    const button = page.getByRole('button', { name: 'panorama', exact: true });
    await expect(button).toHaveAttribute('aria-pressed', 'true');
    const canvas = page.locator('.psv-canvas');
    await expect(canvas).toBeVisible();
    await expect(page.locator('.psv-video-bigbutton')).toBeVisible();
    // 全景适配器的视频元素不附加到 DOM；中央播放按钮出现时首帧已解码且暂停。
    const before = await canvas.screenshot();
    await page.screenshot({ path: testInfo.outputPath('01-perspective-before.png') });
    const box = (await canvas.boundingBox())!;
    // 避开中央播放按钮，否则鼠标动作会触发播放而非视角拖动。
    await page.mouse.move(box.x + box.width * 0.25, box.y + box.height * 0.4);
    await page.mouse.down();
    await page.mouse.move(box.x + box.width * 0.25 + 180, box.y + box.height * 0.4 + 40, { steps: 12 });
    await page.mouse.up();
    await expect
      .poll(async () => {
        const after = await canvas.screenshot();
        return after.equals(before);
      })
      .toBe(false);
    await page.screenshot({ path: testInfo.outputPath('02-perspective-after-drag.png') });
    await button.click();
    await expect(button).toHaveAttribute('aria-pressed', 'false');
    await expect(canvas).toHaveCount(0);
    await page.screenshot({ path: testInfo.outputPath('03-flat-player.png') });
  });

  /** INSV 中已经确认的等距柱状画面复用同一视频视口，并能返回普通播放。 */
  test('uses the panorama player for explicitly projected INSV', async ({ page, data }) => {
    const asset = factory.asset({
      type: AssetTypeEnum.Video,
      originalFileName: 'panorama.insv',
      originalMimeType: 'video/mp4',
      exifInfo: { projectionType: 'EQUIRECTANGULAR' },
    });
    data.addAssets(asset);
    await page.goto(Route.viewAsset({ id: asset.id }));
    const button = page.getByRole('button', { name: 'panorama', exact: true });
    await expect(button).toHaveAttribute('aria-pressed', 'true');
    await expect(page.locator('.psv-canvas')).toBeVisible();
    await expect(page.locator('.psv-video-bigbutton')).toBeVisible();
    await button.click();
    await expect(button).toHaveAttribute('aria-pressed', 'false');
    await expect(page.locator('.psv-canvas')).toHaveCount(0);
  });
});
