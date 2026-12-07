import { BadRequestException, GoneException, NotFoundException } from '@nestjs/common';
import { HlsVideoResolution, VideoCodec } from 'src/enum.js';
import { HlsService } from 'src/services/hls.service.js';
import { eiffelTower, train, waterfall } from 'test/fixtures/media.stub.js';
import { factory } from 'test/small.factory.js';
import { ServiceMocks, newTestService } from 'test/utils.js';

const sessionId = '00000000-0000-0000-0000-000000000000';

describe(HlsService.name, () => {
  let sut: HlsService;
  let mocks: ServiceMocks;

  beforeEach(() => {
    ({ sut, mocks } = newTestService(HlsService));
  });

  describe('getMainPlaylist', () => {
    const auth = factory.auth();
    const assetId = 'asset-1';

    const allCodecs = [VideoCodec.Av1, VideoCodec.Hevc, VideoCodec.H264];
    const allResolutions = [
      HlsVideoResolution.p480,
      HlsVideoResolution.p720,
      HlsVideoResolution.p1080,
      HlsVideoResolution.p1440,
      HlsVideoResolution.p2160,
    ];

    const setup = (
      asset: typeof eiffelTower | typeof waterfall,
      videoCodecs?: VideoCodec[],
      resolutions?: HlsVideoResolution[],
    ) => {
      mocks.access.asset.checkOwnerAccess.mockResolvedValue(new Set([assetId]));
      mocks.systemMetadata.get.mockResolvedValue({
        ffmpeg: { realtime: { enabled: true, videoCodecs, resolutions } },
      });
      mocks.videoStream.getForMainPlaylist.mockResolvedValue(asset);
      mocks.crypto.randomUUID.mockReturnValue(sessionId);
      mocks.websocket.serverSend.mockImplementation((event, ...rest) => {
        if (event !== 'HlsSessionRequest') {
          return;
        }

        const { sessionId: id } = rest[0] as { sessionId: string };
        queueMicrotask(() => sut.onSessionResult({ sessionId: id }));
      });
    };

    it('reuses a live Fork playback lease without a second worker request', async () => {
      setup(eiffelTower);
      const id = '10000000-0000-4000-8000-000000000001';
      const first = await sut.getReusableMainPlaylist(auth, assetId, id);
      const request = mocks.websocket.serverSend.mock.calls.find(([event]) => event === 'HlsSessionRequest')![1] as {
        sessionId: string;
      };
      mocks.videoStream.getSession.mockResolvedValue({
        id: request.sessionId,
        assetId,
        expiresAt: new Date(Date.now() + 60000),
        createdAt: new Date(),
      });
      const second = await sut.getReusableMainPlaylist(auth, assetId, id);
      expect(second).toEqual(first);
      expect(first).toContain('../../../../assets/' + assetId + '/video/stream/');
      expect(mocks.websocket.serverSend.mock.calls.filter(([event]) => event === 'HlsSessionRequest')).toHaveLength(1);
      expect(mocks.access.asset.checkOwnerAccess).toHaveBeenCalledTimes(2);
    });

    it('isolates separate opens and rechecks revoked access before reuse', async () => {
      setup(eiffelTower);
      const first = await sut.getReusableMainPlaylist(auth, assetId, '10000000-0000-4000-8000-000000000001');
      const next = await sut.getReusableMainPlaylist(auth, assetId, '10000000-0000-4000-8000-000000000002');
      expect(next).not.toEqual(first);
      mocks.access.asset.checkOwnerAccess.mockResolvedValue(new Set());
      await expect(
        sut.getReusableMainPlaylist(auth, assetId, '10000000-0000-4000-8000-000000000001'),
      ).rejects.toThrow();
    });

    it('isolates the same open ID across accounts', async () => {
      setup(eiffelTower);
      const id = '10000000-0000-4000-8000-000000000001';
      const first = await sut.getReusableMainPlaylist(auth, assetId, id);
      const other = factory.auth();
      const second = await sut.getReusableMainPlaylist(other, assetId, id);
      expect(other.user.id).not.toEqual(auth.user.id);
      expect(second).not.toEqual(first);
    });

    it('rejects an expired lease without starting another transcode', async () => {
      setup(eiffelTower);
      mocks.videoStream.getSession.mockResolvedValue({
        id: sessionId,
        assetId,
        expiresAt: new Date(0),
        createdAt: new Date(0),
      });
      await expect(
        sut.getReusableMainPlaylist(auth, assetId, '10000000-0000-4000-8000-000000000001'),
      ).rejects.toBeInstanceOf(GoneException);
      expect(mocks.websocket.serverSend).not.toHaveBeenCalled();
    });

    it('registers the listener before a synchronous worker acknowledgement', async () => {
      setup(eiffelTower);
      mocks.websocket.serverSend.mockImplementation((event, ...rest) => {
        if (event === 'HlsSessionRequest')
          sut.onSessionResult({ sessionId: (rest[0] as { sessionId: string }).sessionId });
      });
      await expect(
        sut.getReusableMainPlaylist(auth, assetId, '10000000-0000-4000-8000-000000000003'),
      ).resolves.toContain('#EXTM3U');
    });

    it('does not create a lease for a capability check', async () => {
      setup(eiffelTower);
      expect(await sut.playbackCapabilities()).toEqual({ version: 1, realtimeTranscoding: true });
      expect(mocks.websocket.serverSend).not.toHaveBeenCalled();
    });

    it('offers AV1, HEVC, and H.264 when AV1 is configured and the accelerator supports it', async () => {
      setup(eiffelTower, allCodecs);
      const playlist = await sut.getMainPlaylist(auth, assetId);
      expect(playlist.match(/\/(\d+)\/playlist\.m3u8/g)).toEqual([
        '/2/playlist.m3u8',
        '/0/playlist.m3u8',
        '/1/playlist.m3u8',
        '/3/playlist.m3u8',
        '/4/playlist.m3u8',
        '/6/playlist.m3u8',
        '/7/playlist.m3u8',
        '/5/playlist.m3u8',
        '/8/playlist.m3u8',
      ]);
      expect(playlist).toContain('BANDWIDTH=1080000');
    });

    it('omits AV1 when it is not in the configured codecs', async () => {
      setup(eiffelTower);
      const playlist = await sut.getMainPlaylist(auth, assetId);
      expect(playlist.match(/\/(\d+)\/playlist\.m3u8/g)).toEqual([
        '/2/playlist.m3u8',
        '/1/playlist.m3u8',
        '/4/playlist.m3u8',
        '/7/playlist.m3u8',
        '/5/playlist.m3u8',
        '/8/playlist.m3u8',
      ]);
    });

    it.each([
      { width: 96, height: 64, rotation: 0, expected: '96x64' },
      { width: 64, height: 96, rotation: 0, expected: '64x96' },
      { width: 96, height: 64, rotation: 90, expected: '64x96' },
      { width: 97, height: 65, rotation: 0, expected: '716x480' },
      { width: 960, height: 640, rotation: 0, expected: '720x480' },
    ])(
      'advertises actual encoded dimensions for $width x $height rotated $rotation',
      async ({ width, height, rotation, expected }) => {
        // 偶数小源不放大；奇数源仍按原转码规则缩放；旋转后的方向必须与真实输出相同。
        setup(
          { ...eiffelTower, videoStream: { ...eiffelTower.videoStream, width, height, rotation } },
          [VideoCodec.H264],
          [HlsVideoResolution.p480],
        );
        const playlist = await sut.getMainPlaylist(auth, assetId);
        expect(playlist).toContain(`RESOLUTION=${expected}`);
        // 仍提供最低档播放入口，不能通过移除所有档位掩盖尺寸声明错误。
        expect(playlist).toContain(`${sessionId}/2/playlist.m3u8`);
      },
    );

    it('offers a silent 240p H.264 variant for hover previews without changing configured resolutions', async () => {
      setup(eiffelTower, [VideoCodec.H264], [HlsVideoResolution.p480]);
      const playlist = await sut.getMainPlaylist(auth, assetId, '', true);

      expect(playlist).toContain('RESOLUTION=240x426');
      expect(playlist).toContain(`${sessionId}/17/playlist.m3u8`);
      expect(playlist).toContain('BANDWIDTH=337500');
      expect(playlist).not.toContain('mp4a.40.2');
      expect(playlist).toContain('RESOLUTION=480x852');
      expect(mocks.websocket.serverSend).toHaveBeenCalledWith('HlsSessionRequest', {
        sessionId,
        assetId,
        ownerId: auth.user.id,
        preview: true,
      });
    });

    it('prefixes variant URLs without changing the existing HLS endpoint output', async () => {
      setup(eiffelTower);
      const result = await sut.getMainPlaylist(auth, assetId, 'stream/');

      expect(result.match(/stream\/[\w-]+\/(\d+)\/playlist\.m3u8/g)).toEqual([
        `stream/${sessionId}/2/playlist.m3u8`,
        `stream/${sessionId}/1/playlist.m3u8`,
        `stream/${sessionId}/4/playlist.m3u8`,
        `stream/${sessionId}/7/playlist.m3u8`,
        `stream/${sessionId}/5/playlist.m3u8`,
        `stream/${sessionId}/8/playlist.m3u8`,
      ]);
      expect(result).not.toContain('stream/stream/');
    });

    it('offers every resolution up to the source and derives 4K codec levels (waterfall, 4K, 29.83fps)', async () => {
      setup(waterfall, allCodecs, allResolutions);
      const playlist = await sut.getMainPlaylist(auth, assetId);
      expect(playlist.match(/\/(\d+)\/playlist\.m3u8/g)).toEqual([
        '/2/playlist.m3u8',
        '/0/playlist.m3u8',
        '/1/playlist.m3u8',
        '/3/playlist.m3u8',
        '/4/playlist.m3u8',
        '/6/playlist.m3u8',
        '/7/playlist.m3u8',
        '/5/playlist.m3u8',
        '/9/playlist.m3u8',
        '/8/playlist.m3u8',
        '/10/playlist.m3u8',
        '/12/playlist.m3u8',
        '/11/playlist.m3u8',
        '/13/playlist.m3u8',
        '/14/playlist.m3u8',
      ]);
    });

    it('throws BadRequestException when realtime transcoding is disabled', async () => {
      mocks.access.asset.checkOwnerAccess.mockResolvedValue(new Set([assetId]));
      mocks.systemMetadata.get.mockResolvedValue({ ffmpeg: { realtime: { enabled: false } } });
      await expect(sut.getMainPlaylist(auth, assetId)).rejects.toBeInstanceOf(BadRequestException);
    });

    it('throws NotFoundException when asset is not yet ready for streaming', async () => {
      mocks.access.asset.checkOwnerAccess.mockResolvedValue(new Set([assetId]));
      mocks.systemMetadata.get.mockResolvedValue({ ffmpeg: { realtime: { enabled: true } } });
      await expect(sut.getMainPlaylist(auth, assetId)).rejects.toBeInstanceOf(NotFoundException);
    });
  });

  describe('getMediaPlaylist', () => {
    const auth = factory.auth();
    const assetId = 'asset-1';
    const fixtures = [eiffelTower, waterfall, train];

    it.each(fixtures)('creates one-second independently seekable segments for $originalPath', async (data) => {
      mocks.access.asset.checkOwnerAccess.mockResolvedValue(new Set([assetId]));
      mocks.videoStream.getForMediaPlaylist.mockResolvedValue(data);
      const playlist = await sut.getMediaPlaylist(auth, assetId, sessionId, 0);
      expect(playlist).toContain('#EXT-X-TARGETDURATION:1');
      expect(playlist).toContain('#EXT-X-MAP:URI="init.mp4"');
      expect(playlist).toContain('#EXT-X-ENDLIST');
      const segmentDurations = playlist
        .matchAll(/#EXTINF:([\d.]+)/g)
        .map(([, duration]) => Number(duration))
        .toArray();
      expect(segmentDurations.length).toBeGreaterThan(1);
      expect(Math.max(...segmentDurations)).toBeLessThanOrEqual(1.05);
    });

    it('throws NotFoundException when the session/asset cannot be loaded', async () => {
      mocks.access.asset.checkOwnerAccess.mockResolvedValue(new Set([assetId]));
      await expect(sut.getMediaPlaylist(auth, assetId, sessionId, 0)).rejects.toBeInstanceOf(NotFoundException);
    });

    it('prewarms transcoding at the segment containing the hinted position', async () => {
      mocks.access.asset.checkOwnerAccess.mockResolvedValue(new Set([assetId]));
      mocks.videoStream.getForMediaPlaylist.mockResolvedValue(eiffelTower);
      await sut.getMediaPlaylist(auth, assetId, sessionId, 1, 10.5);
      expect(mocks.websocket.serverSend).toHaveBeenCalledWith('HlsSegmentRequest', {
        sessionId,
        assetId,
        variantIndex: 1,
        segmentIndex: 10,
      });
    });

    it('does not prewarm a new variant before the client requests its actual seek segment', async () => {
      mocks.access.asset.checkOwnerAccess.mockResolvedValue(new Set([assetId]));
      mocks.videoStream.getSession.mockResolvedValue({ id: sessionId, assetId } as never);
      mocks.storage.checkFileExists.mockResolvedValue(true);
      await sut.getSegment(auth, assetId, sessionId, 0, 'seg_5.m4s');

      mocks.videoStream.getForMediaPlaylist.mockResolvedValue(eiffelTower);
      await sut.getMediaPlaylist(auth, assetId, sessionId, 1);
      expect(mocks.websocket.serverSend).not.toHaveBeenCalledWith('HlsSegmentRequest', expect.anything());
    });

    it('prewarms the first segment when no position hint is provided', async () => {
      mocks.access.asset.checkOwnerAccess.mockResolvedValue(new Set([assetId]));
      mocks.videoStream.getForMediaPlaylist.mockResolvedValue(eiffelTower);
      await sut.getMediaPlaylist(auth, assetId, sessionId, 1);
      expect(mocks.websocket.serverSend).toHaveBeenCalledWith('HlsSegmentRequest', {
        sessionId,
        assetId,
        variantIndex: 1,
        segmentIndex: 0,
      });
    });

    it('does not prewarm the variant the session is already playing', async () => {
      mocks.access.asset.checkOwnerAccess.mockResolvedValue(new Set([assetId]));
      mocks.videoStream.getSession.mockResolvedValue({ id: sessionId, assetId } as never);
      mocks.storage.checkFileExists.mockResolvedValue(true);
      await sut.getSegment(auth, assetId, sessionId, 1, 'seg_5.m4s');

      mocks.videoStream.getForMediaPlaylist.mockResolvedValue(eiffelTower);
      await sut.getMediaPlaylist(auth, assetId, sessionId, 1, 12.5);
      expect(mocks.websocket.serverSend).not.toHaveBeenCalledWith('HlsSegmentRequest', expect.anything());
    });
  });

  describe('getSegment', () => {
    const auth = factory.auth();
    const assetId = 'asset-1';
    const variantIndex = 0;

    beforeEach(() => {
      mocks.access.asset.checkOwnerAccess.mockResolvedValue(new Set([assetId]));
      mocks.videoStream.getSession.mockResolvedValue({ id: sessionId, assetId } as never);
      mocks.storage.checkFileExists.mockResolvedValue(true);
      mocks.storage.stat.mockResolvedValue({ size: 1024 } as never);
    });

    // 预热被切换中断留下的空文件，不能作为 HTTP 200 缓存头返回。
    it('waits for a published init when a zero-byte init path already exists', async () => {
      mocks.storage.stat.mockResolvedValue({ size: 0 } as never);
      let completed = false;
      const pending = sut.getSegment(auth, assetId, sessionId, variantIndex, 'init.mp4').then((value) => {
        completed = true;
        return value;
      });
      await new Promise((resolve) => setImmediate(resolve));
      expect(completed).toBe(false);
      expect(mocks.websocket.serverSend).toHaveBeenCalledWith(
        'HlsSegmentRequest',
        expect.objectContaining({ variantIndex }),
      );
      mocks.storage.stat.mockResolvedValue({ size: 1024 } as never);
      sut.onInitResult({ sessionId, variantIndex });
      await expect(pending).resolves.toBeDefined();
    });

    it('rejects an init-ready event that still exposes an empty file', async () => {
      mocks.storage.stat.mockResolvedValue({ size: 0 } as never);
      const pending = sut.getSegment(auth, assetId, sessionId, variantIndex, 'init.mp4');
      await new Promise((resolve) => setImmediate(resolve));
      sut.onInitResult({ sessionId, variantIndex });
      await expect(pending).rejects.toMatchObject({ status: 503 });
    });

    it('emits HlsHeartbeat with segmentIndex 0 for the first init.mp4 request', async () => {
      await sut.getSegment(auth, assetId, sessionId, variantIndex, 'init.mp4');
      expect(mocks.websocket.serverSend).toHaveBeenCalledWith('HlsHeartbeat', {
        sessionId,
        variantIndex,
        segmentIndex: 0,
      });
    });

    it('waits for init.mp4 readiness instead of the first media segment', async () => {
      mocks.storage.checkFileExists.mockResolvedValue(false);
      const pending = sut.getSegment(auth, assetId, sessionId, variantIndex, 'init.mp4');
      await new Promise((resolve) => setImmediate(resolve));

      expect(mocks.websocket.serverSend).toHaveBeenCalledWith('HlsSegmentRequest', {
        sessionId,
        assetId,
        variantIndex,
        segmentIndex: 0,
      });
      mocks.storage.checkFileExists.mockResolvedValue(true);
      sut.onInitResult({ sessionId, variantIndex });

      await expect(pending).resolves.toBeDefined();
    });

    it('does not wait after a media segment appears between existence checks', async () => {
      mocks.storage.checkFileExists.mockResolvedValueOnce(false).mockResolvedValueOnce(true);

      await expect(sut.getSegment(auth, assetId, sessionId, variantIndex, 'seg_0.m4s')).resolves.toBeDefined();
      expect(mocks.websocket.serverSend).not.toHaveBeenCalledWith('HlsSegmentRequest', expect.anything());
      expect(mocks.storage.checkFileExists).toHaveBeenCalledTimes(2);
    });

    it('does not wait after init.mp4 appears between existence checks', async () => {
      mocks.storage.checkFileExists.mockResolvedValueOnce(false).mockResolvedValueOnce(true);

      await expect(sut.getSegment(auth, assetId, sessionId, variantIndex, 'init.mp4')).resolves.toBeDefined();
      expect(mocks.websocket.serverSend).not.toHaveBeenCalledWith('HlsSegmentRequest', expect.anything());
      expect(mocks.storage.checkFileExists).toHaveBeenCalledTimes(3);
    });

    it('emits HlsHeartbeat with the parsed segment number for seg_K.m4s', async () => {
      await sut.getSegment(auth, assetId, sessionId, variantIndex, 'seg_5.m4s');
      expect(mocks.websocket.serverSend).toHaveBeenCalledWith('HlsHeartbeat', {
        sessionId,
        variantIndex,
        segmentIndex: 5,
      });
    });

    it('returns lastRequested + 1 for init.mp4 without a target segment', async () => {
      await sut.getSegment(auth, assetId, sessionId, variantIndex, 'seg_5.m4s');
      mocks.websocket.serverSend.mockClear();
      await sut.getSegment(auth, assetId, sessionId, variantIndex, 'init.mp4');
      expect(mocks.websocket.serverSend).toHaveBeenCalledWith('HlsHeartbeat', {
        sessionId,
        variantIndex,
        segmentIndex: 6,
      });
    });

    it('updates lastRequested on a backward-seek segment request', async () => {
      await sut.getSegment(auth, assetId, sessionId, variantIndex, 'seg_5.m4s');
      await sut.getSegment(auth, assetId, sessionId, variantIndex, 'seg_3.m4s');
      mocks.websocket.serverSend.mockClear();
      await sut.getSegment(auth, assetId, sessionId, variantIndex, 'init.mp4');
      expect(mocks.websocket.serverSend).toHaveBeenCalledWith('HlsHeartbeat', {
        sessionId,
        variantIndex,
        segmentIndex: 4,
      });
    });

    it('tracks segment state per session independently', async () => {
      await sut.getSegment(auth, assetId, 'session-a', variantIndex, 'seg_5.m4s');
      await sut.getSegment(auth, assetId, 'session-b', variantIndex, 'seg_2.m4s');
      mocks.websocket.serverSend.mockClear();
      await sut.getSegment(auth, assetId, 'session-a', variantIndex, 'init.mp4');
      await sut.getSegment(auth, assetId, 'session-b', variantIndex, 'init.mp4');
      expect(mocks.websocket.serverSend).toHaveBeenCalledWith('HlsHeartbeat', {
        sessionId: 'session-a',
        variantIndex,
        segmentIndex: 6,
      });
      expect(mocks.websocket.serverSend).toHaveBeenCalledWith('HlsHeartbeat', {
        sessionId: 'session-b',
        variantIndex,
        segmentIndex: 3,
      });
    });

    it('rejects pending waiters for the previous variant on variant change', async () => {
      mocks.storage.checkFileExists.mockResolvedValueOnce(false).mockResolvedValueOnce(false);

      const pending = sut.getSegment(auth, assetId, sessionId, 0, 'seg_1.m4s');
      await new Promise((resolve) => setImmediate(resolve));
      await sut.getSegment(auth, assetId, sessionId, 1, 'seg_1.m4s');

      await expect(pending).rejects.toThrow('Variant changed');
    });

    it('throws NotFoundException when the session does not exist', async () => {
      mocks.videoStream.getSession.mockReset();
      await expect(sut.getSegment(auth, assetId, sessionId, variantIndex, 'init.mp4')).rejects.toBeInstanceOf(
        NotFoundException,
      );
    });

    it('uses the initSegment hint for init.mp4', async () => {
      await sut.getSegment(auth, assetId, sessionId, variantIndex, 'init.mp4', 7);
      expect(mocks.websocket.serverSend).toHaveBeenCalledWith('HlsHeartbeat', {
        sessionId,
        variantIndex,
        segmentIndex: 7,
      });
    });

    it('prefers the initSegment hint over the lastRequested + 1 fallback', async () => {
      await sut.getSegment(auth, assetId, sessionId, variantIndex, 'seg_5.m4s'); // fallback would be 6
      mocks.websocket.serverSend.mockClear();
      await sut.getSegment(auth, assetId, sessionId, variantIndex, 'init.mp4', 10);
      expect(mocks.websocket.serverSend).toHaveBeenCalledWith('HlsHeartbeat', {
        sessionId,
        variantIndex,
        segmentIndex: 10,
      });
    });

    it('ignores the initSegment hint for media segment requests (the filename wins)', async () => {
      await sut.getSegment(auth, assetId, sessionId, variantIndex, 'seg_5.m4s', 99);
      expect(mocks.websocket.serverSend).toHaveBeenCalledWith('HlsHeartbeat', {
        sessionId,
        variantIndex,
        segmentIndex: 5,
      });
    });
  });

  describe('endSession', () => {
    it('emits HlsSessionEnd', async () => {
      const auth = factory.auth();
      const assetId = 'asset-1';
      mocks.access.asset.checkOwnerAccess.mockResolvedValue(new Set([assetId]));
      await sut.endSession(auth, assetId, sessionId);
      expect(mocks.websocket.serverSend).toHaveBeenCalledWith('HlsSessionEnd', { sessionId });
    });
  });
});
