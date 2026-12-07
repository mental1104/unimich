import { MediaAiLaneLimits, runMediaAiBatches } from 'src/media-ai/schedule.js';

/** 照片专用通道的配置不改变旧版默认调度，恢复后也不能借给视频。 */
describe('media AI stage lane limits', () => {
  /** 没有覆盖值时，两类媒体仍使用原通道池上限。 */
  it('keeps the shared pool limit when the override is not configured', () => {
    const lanes = new MediaAiLaneLimits(3);
    expect([lanes.forProfile('photo'), lanes.forProfile('video')]).toEqual([3, 3]);
  });

  /** 限流将照片和视频一起退到一条，随后分别恢复到配置内的上限。 */
  it('recovers one lane per twelve successes without giving the fourth lane to video', () => {
    const lanes = new MediaAiLaneLimits(4, { photo: 4, video: 3 });
    expect([lanes.forProfile('photo'), lanes.forProfile('video')]).toEqual([4, 3]);
    for (let index = 0; index < 11; index++) lanes.completed();
    lanes.backOff();
    for (let index = 0; index < 11; index++) lanes.completed();
    expect([lanes.forProfile('photo'), lanes.forProfile('video')]).toEqual([1, 1]);
    lanes.completed();
    expect([lanes.forProfile('photo'), lanes.forProfile('video')]).toEqual([2, 2]);
    for (let index = 0; index < 24; index++) lanes.completed();
    expect([lanes.forProfile('photo'), lanes.forProfile('video')]).toEqual([4, 3]);
  });
});

/** 保证耗时更久的照片阶段不会挡住整个视频和分组队列。 */
describe('media AI batch scheduling', () => {
  /** 定向批次到达终点后，其余阶段仍继续。 */
  it('interleaves stages in priority order and drains the remaining stages', async () => {
    const order: string[] = [];
    /**
    @param label 模拟阶段名称。
    @param count 该阶段仍有的批次数。
    @returns 每次异步迭代消化一批。
    */
    async function* stage(label: string, count: number): AsyncGenerator<void, void> {
      await Promise.resolve();
      for (let index = 0; index < count; index++) {
        order.push(label);
        yield;
      }
    }
    await runMediaAiBatches([stage('photo', 3), stage('group', 2), stage('video', 1)], new AbortController().signal);
    expect(order).toEqual(['photo', 'group', 'video', 'photo', 'group', 'photo']);
  });

  /** 停止信号使挂起的阶段收尾，后续阶段不会启动。 */
  it('stops before advancing another stage', async () => {
    const controller = new AbortController();
    const order: string[] = [];
    /** 模拟在当前批结束时收到停止信号。 */
    async function* photo(): AsyncGenerator<void, void> {
      try {
        await Promise.resolve();
        controller.abort();
        yield;
      } finally {
        order.push('closed');
      }
    }
    /** 这个阶段应保持未开始。 */
    async function* video(): AsyncGenerator<void, void> {
      await Promise.resolve();
      order.push('video');
      yield;
    }
    await runMediaAiBatches([photo(), video()], controller.signal);
    expect(order).toEqual(['closed']);
  });
});
