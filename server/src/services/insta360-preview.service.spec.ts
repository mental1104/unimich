import { BadRequestException, ServiceUnavailableException } from '@nestjs/common';
import { AccessRepository } from 'src/repositories/access.repository.js';
import { AssetRepository } from 'src/repositories/asset.repository.js';
import { LoggingRepository } from 'src/repositories/logging.repository.js';
import { Insta360PreviewService } from 'src/services/insta360-preview.service.js';
import { inspectInsta360Preview, locateInsta360Preview, startInsta360Preview } from 'src/utils/insta360-preview.js';
import { INSTA360_STREAM_VERSION, insta360StreamStatus, startInsta360Stream } from 'src/utils/insta360-stream.js';
import { newAccessRepositoryMock } from 'test/repositories/access.repository.mock.js';
import { newAssetRepositoryMock } from 'test/repositories/asset.repository.mock.js';
import { factory } from 'test/small.factory.js';

vi.mock('src/utils/insta360-preview.js', () => ({
  locateInsta360Preview: vi.fn(),
  inspectInsta360Preview: vi.fn(),
  startInsta360Preview: vi.fn(),
  insta360Output: vi.fn(),
  touchInsta360Preview: vi.fn(),
}));
vi.mock('src/utils/insta360-stream.js', () => ({
  INSTA360_STREAM_VERSION: 'hls-test',
  INSTA360_STREAM_FILE: /^(master\.m3u8|low-000000\.ts)$/,
  inspectInsta360Stream: vi.fn(),
  insta360StreamStatus: vi.fn(),
  insta360StreamFile: vi.fn(),
  touchInsta360Stream: vi.fn(),
  startInsta360Stream: vi.fn(),
  readInsta360StreamPlaylist: vi.fn(),
}));

/** 用官方授权规则核验自定义预览入口；缓存命中也必须先检查资产访问权。 */
describe(Insta360PreviewService.name, () => {
  const auth = factory.auth(),
    id = '00000000-0000-4000-8000-000000000001';
  const access = newAccessRepositoryMock(),
    assets = newAssetRepositoryMock();
  let service: Insta360PreviewService;
  beforeEach(() => {
    vi.stubEnv('IMMICH_FORK_INSTA360_ENABLED', 'true');
    vi.clearAllMocks();
    access.asset.checkOwnerAccess.mockResolvedValue(new Set([id]));
    assets.getForVideo.mockResolvedValue({ originalPath: '/fixtures/source.insv', encodedVideoPath: null });
    vi.mocked(locateInsta360Preview).mockResolvedValue({ root: '/cache', key: 'key', input: '/fixtures/source.insv' });
    service = new Insta360PreviewService(
      access as unknown as AccessRepository,
      assets as unknown as AssetRepository,
      LoggingRepository.create(),
    );
  });
  afterEach(() => vi.unstubAllEnvs());

  it('keeps status reads idle without invoking generation', async () => {
    vi.mocked(inspectInsta360Preview).mockResolvedValue('idle');
    expect(await service.status(auth, id)).toEqual({ state: 'idle' });
    expect(startInsta360Preview).not.toHaveBeenCalled();
  });
  it('rejects unauthorized access before touching the cache', async () => {
    access.asset.checkOwnerAccess.mockResolvedValue(new Set());
    await expect(service.prepare(auth, id)).rejects.toBeInstanceOf(BadRequestException);
    expect(locateInsta360Preview).not.toHaveBeenCalled();
    expect(startInsta360Preview).not.toHaveBeenCalled();
  });
  it('rejects other media formats without starting a renderer', async () => {
    assets.getForVideo.mockResolvedValue({ originalPath: '/fixtures/source.mp4', encodedVideoPath: null });
    await expect(service.prepare(auth, id)).rejects.toBeInstanceOf(BadRequestException);
    expect(startInsta360Preview).not.toHaveBeenCalled();
  });
  it('starts only for explicit playback requests and reports capacity errors', async () => {
    vi.mocked(startInsta360Preview).mockResolvedValue('processing');
    expect(await service.prepare(auth, id)).toEqual({ state: 'processing' });
    vi.mocked(startInsta360Preview).mockResolvedValue('busy');
    await expect(service.prepare(auth, id)).rejects.toBeInstanceOf(ServiceUnavailableException);
  });
  it('honors the deployment feature switch before looking up a source', async () => {
    vi.stubEnv('IMMICH_FORK_INSTA360_ENABLED', 'false');
    await expect(service.prepare(auth, id)).rejects.toBeInstanceOf(ServiceUnavailableException);
    expect(assets.getForVideo).not.toHaveBeenCalled();
  });

  it('reads HLS status without creating a renderer', async () => {
    vi.mocked(insta360StreamStatus).mockResolvedValue({ state: 'idle', complete: false, durationSeconds: undefined });
    expect(await service.streamStatus(auth, id)).toEqual({
      state: 'idle',
      complete: false,
      durationSeconds: undefined,
    });
    expect(startInsta360Preview).not.toHaveBeenCalled();
    expect(locateInsta360Preview).toHaveBeenCalledWith(id, '/fixtures/source.insv', INSTA360_STREAM_VERSION);
  });
  it('returns playable first-segment state while HLS generation is incomplete', async () => {
    vi.mocked(startInsta360Stream).mockResolvedValue('ready');
    vi.mocked(insta360StreamStatus).mockResolvedValue({ state: 'ready', complete: false, durationSeconds: 100 });
    expect(await service.prepareStream(auth, id)).toEqual({ state: 'ready', complete: false, durationSeconds: 100 });
    expect(startInsta360Stream).toHaveBeenCalledWith(
      expect.anything(),
      expect.stringContaining('insta360-stream.js'),
      0,
    );
  });
  /** 播放位置只用于有界窗口需求，不能把无效值透传给生成器。 */
  it('validates playback progress and preserves the stream capacity contract', async () => {
    for (const seconds of [-1, NaN, Infinity])
      await expect(service.prepareStream(auth, id, seconds)).rejects.toBeInstanceOf(BadRequestException);
    expect(startInsta360Stream).not.toHaveBeenCalled();
    vi.mocked(startInsta360Stream).mockResolvedValue('busy');
    await expect(service.prepareStream(auth, id, 12)).rejects.toBeInstanceOf(ServiceUnavailableException);
    expect(startInsta360Stream).toHaveBeenCalledWith(
      expect.anything(),
      expect.stringContaining('insta360-stream.js'),
      12,
    );
  });
  it('checks HLS asset permissions before source lookup or fragment access', async () => {
    access.asset.checkOwnerAccess.mockResolvedValue(new Set());
    await expect(service.streamFile(auth, id, 'low-000000.ts')).rejects.toBeInstanceOf(BadRequestException);
    expect(locateInsta360Preview).not.toHaveBeenCalled();
  });
});
