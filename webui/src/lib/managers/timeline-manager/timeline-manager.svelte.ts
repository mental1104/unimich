import { VirtualScrollManager } from '#lib/managers/VirtualScrollManager/VirtualScrollManager.svelte.ts';
import { authManager } from '#lib/managers/auth-manager.svelte.ts';
import { eventManager } from '#lib/managers/event-manager.svelte.ts';
import { GroupInsertionCache } from '#lib/managers/timeline-manager/group-insertion-cache.svelte.ts';
import { updateTimelineMonthViewportProximity } from '#lib/managers/timeline-manager/internal/intersection-support.svelte.ts';
import { updateGeometry } from '#lib/managers/timeline-manager/internal/layout-support.svelte.ts';
import { loadFromTimeBuckets } from '#lib/managers/timeline-manager/internal/load-support.svelte.ts';
import {
  findClosestTimelineMonthForDate,
  findTimelineMonthForAsset as findTimelineMonthForAssetUtil,
  findTimelineMonthForDate,
  getAssetWithOffset,
  getTimelineMonthByDate,
  retrieveRange as retrieveRangeUtil,
} from '#lib/managers/timeline-manager/internal/search-support.svelte.ts';
import { WebsocketSupport } from '#lib/managers/timeline-manager/internal/websocket-support.svelte.ts';
import { userPreferencesManager } from '#lib/managers/user-preferences-manager.svelte.ts';
import type { timelineExclusions } from '#lib/queries/collection.query.ts';
import { randomPageSize } from '#lib/queries/search.query.ts';
import { updateStackedAssetInTimeline } from '#lib/utils/actions.ts';
import { CancellableTask } from '#lib/utils/cancellable-task.ts';
import {
  getOrderingDate,
  isAssetResponseDto,
  setDifference,
  toTimelineAsset,
  type TimelineDateTime,
  type TimelineYearMonth,
} from '#lib/utils/timeline-util.ts';
import {
  AssetOrder,
  AssetOrderBy,
  AssetTypeEnum,
  AssetVisibility,
  getAssetInfo,
  getTimeBuckets,
  type AssetResponseDto,
} from '@immich/sdk';
import { clamp, debounce, isEqual, shuffle } from 'lodash-es';
import { SvelteDate, SvelteSet } from 'svelte/reactivity';
import { isMismatched, updateObject } from './internal/utils.svelte';
import { SceneStackSupport } from './scene-stacks.ts';
import { TimelineDay } from './timeline-day.svelte';
import { postTimeline } from './timeline-exclusions.ts';
import { TimelineMonth } from './timeline-month.svelte';
import type {
  AssetDescriptor,
  Direction,
  MoveAsset,
  ScrubberMonth,
  TimelineAsset,
  TimelineManagerOptions,
  Viewport,
} from './types';

type ViewportTopMonthIntersection = {
  month: TimelineMonth | undefined;
  // Where viewport top intersects month (0 = month top, 1 = month bottom)
  viewportTopRatioInMonth: number;
  // Where month bottom is in viewport (0 = viewport top, 1 = viewport bottom)
  monthBottomViewportRatio: number;
};
export class TimelineManager extends VirtualScrollManager {
  /** 外层显示状态随本时间线销毁，原生叠放不受影响。 */
  readonly sceneStacks = new SceneStackSupport(this);
  override bottomSectionHeight = $state(60);

  override bodySectionHeight = $derived.by(() => {
    let height = 0;
    for (const month of this.months) {
      height += month.height;
    }
    return height;
  });

  assetCount = $derived.by(() => {
    let count = 0;
    for (const month of this.months) {
      count += month.assetsCount;
    }
    return count;
  });

  isInitialized = $state(false);
  isScrollingOnLoad = false;
  months: TimelineMonth[] = $state([]);
  // 大图只显示本相簿中的堆叠成员。添加照片时的已选、禁用状态由 albumAssets 单独维护。
  readonly albumStackAssetIds = new SvelteSet<string>();
  albumAssets: Set<string> = new SvelteSet();
  scrubberMonths: ScrubberMonth[] = $state([]);
  scrubberTimelineHeight: number = $state(0);
  viewportTopMonthIntersection: ViewportTopMonthIntersection | undefined;
  limitedScroll = $derived(this.maxScrollPercent < 0.5);
  initTask = new CancellableTask(
    () => {
      this.isInitialized = true;
      if (this.#options.albumId || this.#options.personId) {
        return;
      }
      this.connect();
    },
    () => {
      this.disconnect();
      this.isInitialized = false;
    },
    () => void 0,
  );

  static #INIT_OPTIONS = {};
  // 实时事件不带相簿成员和完整搜索条件，重新查询后再展示，避免直接插入已排除的照片。
  #refreshExcluded = debounce(
    () => {
      if (this.exclusions && this.isInitialized) void this.updateOptions(this.#options, true);
    },
    350,
    { maxWait: 2500 },
  );
  #websocketSupport: WebsocketSupport | undefined;
  exclusions: Awaited<ReturnType<typeof timelineExclusions>>;
  #options: TimelineManagerOptions = TimelineManager.#INIT_OPTIONS;
  #updatingViewportProximities = false;
  #scrollableElement: HTMLElement | undefined = $state();
  #unsubscribes: Array<() => void> = [];

  get showAssetOwners() {
    return userPreferencesManager.showAssetOwners;
  }

  setShowAssetOwners(value: boolean) {
    userPreferencesManager.showAssetOwners = value;
  }

  toggleShowAssetOwners() {
    userPreferencesManager.showAssetOwners = !userPreferencesManager.showAssetOwners;
  }

  constructor() {
    super();

    this.#unsubscribes.push(
      eventManager.on({
        PanoramaThumbnailLayout: (userId) => {
          if (!authManager.authenticated || authManager.user.id !== userId || authManager.isSharedLink) return;
          // 原生时间线的几何不是derived状态；异步识别完成后同步重排已加载月份，避免卡片缩窄但留下空洞。
          for (const month of this.months) {
            if (month.isLoaded) updateGeometry(this, month, { invalidateHeight: true });
          }
          this.updateViewportProximities();
        },
        AssetUpdate: (asset: AssetResponseDto) => {
          const timelineAsset = toTimelineAsset(asset);
          if (this.#options.albumId || this.#options.personId) {
            this.#updateAssets([timelineAsset]);
          } else {
            this.upsertAssets([timelineAsset]);
          }
        },
        AssetsArchive: (assetIds) => this.update(assetIds, (asset) => (asset.visibility = AssetVisibility.Archive)),
        AssetsUnarchive: (assets) => {
          if (this.#options.visibility === AssetVisibility.Archive) {
            this.removeAssets(assets.map((asset) => asset.id));
          } else {
            this.upsertAssets(assets);
          }
        },
        AlbumAddAssets: ({ albumIds, assetIds }) => {
          if (this.exclusions?.albumIds?.some((id) => albumIds.includes(id))) this.removeAssets(assetIds);
        },
        AlbumRemoveAssets: ({ assetIds, albumIds }) => {
          if (this.exclusions?.albumIds?.some((id) => albumIds.includes(id))) this.#refreshExcluded();

          if (this.#options.albumId && albumIds.includes(this.#options.albumId)) {
            this.removeAssets(assetIds);
          }
        },
        StackCreate: (stack) => {
          if (this.#options.withStacked) {
            updateStackedAssetInTimeline(this, stack);
          }
        },
        StackDelete: ({ assets }) => {
          if (!this.#options.withStacked) {
            return;
          }
          this.update(
            assets.map((asset) => asset.id),
            (asset) => (asset.stack = null),
          );
          this.upsertAssets(assets.map((asset) => toTimelineAsset(asset)));
        },
        StackUpdate: (stack) => {
          if (!this.#options.withStacked) {
            return;
          }
          // unstack and re-stack
          this.update(
            stack.assets.map((asset) => asset.id),
            (asset) => (asset.stack = null),
          );
          this.upsertAssets(stack.assets.map((asset) => toTimelineAsset(asset)));
          updateStackedAssetInTimeline(this, stack);
        },
      }),
    );
  }

  override get scrollTop(): number {
    return this.#scrollableElement?.scrollTop ?? 0;
  }

  set scrollableElement(element: HTMLElement | undefined) {
    this.#scrollableElement = element;
  }

  scrollTo(top: number) {
    this.#scrollableElement?.scrollTo({ top });
    this.updateSlidingWindow();
  }

  scrollBy(y: number) {
    this.#scrollableElement?.scrollBy(0, y);
    this.updateSlidingWindow();
  }

  async *assetsIterator(options?: {
    startTimelineMonth?: TimelineMonth;
    startTimelineDay?: TimelineDay;
    startAsset?: TimelineAsset;
    direction?: Direction;
  }) {
    const direction = options?.direction ?? 'earlier';
    let { startTimelineDay, startAsset } = options ?? {};
    for (const timelineMonth of this.timelineMonthIterator({
      direction,
      startTimelineMonth: options?.startTimelineMonth,
    })) {
      await this.loadTimelineMonth(timelineMonth.yearMonth, { cancelable: false });
      yield* timelineMonth.assetsIterator({ startTimelineDay, startAsset, direction });
      startTimelineDay = startAsset = undefined;
    }
  }

  *timelineMonthIterator(options?: { direction?: Direction; startTimelineMonth?: TimelineMonth }) {
    const isEarlier = options?.direction === 'earlier';
    let startIndex = options?.startTimelineMonth
      ? this.months.indexOf(options.startTimelineMonth)
      : isEarlier
        ? 0
        : this.months.length - 1;

    while (startIndex >= 0 && startIndex < this.months.length) {
      yield this.months[startIndex];
      startIndex += isEarlier ? 1 : -1;
    }
  }

  connect() {
    if (this.#websocketSupport) {
      throw new Error('TimelineManager already connected');
    }
    this.#websocketSupport = new WebsocketSupport(this);
    this.#websocketSupport.connectWebsocketEvents();
  }

  disconnect() {
    if (!this.#websocketSupport) {
      return;
    }
    this.#websocketSupport.disconnectWebsocketEvents();
    this.#websocketSupport = undefined;
  }

  #calculateMonthBottomViewportRatio(month: TimelineMonth | undefined) {
    if (!month) {
      return 0;
    }
    const windowHeight = this.visibleWindow.bottom - this.visibleWindow.top;
    const bottomOfMonth = month.top + month.height;
    const bottomOfMonthInViewport = bottomOfMonth - this.visibleWindow.top;
    return clamp(bottomOfMonthInViewport / windowHeight, 0, 1);
  }

  #calculateVewportTopRatioInMonth(month: TimelineMonth | undefined) {
    if (!month) {
      return 0;
    }
    return clamp((this.visibleWindow.top - month.top) / month.height, 0, 1);
  }

  override updateViewportProximities() {
    if (
      this.#updatingViewportProximities ||
      !this.isInitialized ||
      this.visibleWindow.bottom === this.visibleWindow.top
    ) {
      return;
    }
    this.#updatingViewportProximities = true;

    for (const month of this.months) {
      updateTimelineMonthViewportProximity(this, month);
      if (month.isInOrNearViewport && month.isLoaded) {
        for (const day of month.timelineDays) {
          day.updateAssetBoundaries();
        }
      }
    }

    const month = this.months.find((month) => month.isInViewport);
    const viewportTopRatioInMonth = this.#calculateVewportTopRatioInMonth(month);
    const monthBottomViewportRatio = this.#calculateMonthBottomViewportRatio(month);

    this.viewportTopMonthIntersection = {
      month,
      monthBottomViewportRatio,
      viewportTopRatioInMonth,
    };

    this.#updatingViewportProximities = false;
  }

  clearDeferredLayout(month: TimelineMonth) {
    const hasDeferred = month.timelineDays.some((group) => group.deferredLayout);
    if (hasDeferred) {
      updateGeometry(this, month, { invalidateHeight: true, noDefer: true });
      for (const group of month.timelineDays) {
        group.deferredLayout = false;
      }
    }
  }

  #mapOrder?: string[];
  #randomGroup(page: number, offset: number, after?: string) {
    // 使用连续虚拟月复用时间线的懒加载、取消与大图导航，照片拍摄时间保持原值。
    return new TimelineMonth(
      this,
      { year: 2000 + Math.floor(page / 12), month: 1 + (page % 12) },
      1,
      false,
      undefined,
      undefined,
      { page, offset, after },
    );
  }
  async #loadRandomGroup(group: TimelineMonth, signal: AbortSignal) {
    const position = group.random!;
    let offset = position.offset;
    const map = this.#mapOrder;
    while (!signal.aborted && this.months.at(-1) === group) {
      const selectedIds = map?.slice(offset, offset + randomPageSize);
      if (selectedIds?.length === 0) {
        this.months.pop();
        return;
      }
      const batch = await postTimeline('bucket', { ...this.#options, timeBucket: 'random' }, this.exclusions, signal, {
        after: position.after,
        selectedIds,
      });
      if (signal.aborted || this.months.at(-1) !== group) return;
      offset += selectedIds?.length ?? 0;
      const last = batch.id.at(-1);
      if (!last) {
        if (map && offset < map.length) continue;
        this.months.pop();
        return;
      }
      group.addAssets(batch, true);
      if ('members' in batch && Array.isArray(batch.members)) {
        for (const ids of batch.members) if (ids) for (const id of ids) this.albumStackAssetIds.add(id);
      }
      if (map ? offset < map.length : batch.id.length === randomPageSize && last !== position.after) {
        const next = this.#randomGroup(position.page + 1, offset, map ? undefined : last);
        this.months.push(next);
        if (this.isInitialized) updateGeometry(this, next, { invalidateHeight: true });
      }
      return;
    }
  }

  async #initializeTimelineMonths(signal: AbortSignal) {
    const { sceneStacks: _, ...nativeOptions } = this.#options;
    this.exclusions = undefined;
    if (
      authManager.authenticated &&
      !authManager.isSharedLink &&
      !nativeOptions.albumId &&
      !nativeOptions.personId &&
      !nativeOptions.isTrashed &&
      (!nativeOptions.visibility || nativeOptions.visibility === AssetVisibility.Timeline)
    ) {
      const { timelineExclusions } = await import('#lib/queries/collection.query.ts');
      const exclusions = await timelineExclusions(
        signal,
        this.#options.sceneStacks !== undefined && !!nativeOptions.withPartners,
      );
      if (signal.aborted) return;
      // 最近添加使用 Fork 月桶，按整组版本的最后添加时间定位封面。
      const recent = nativeOptions.orderBy === AssetOrderBy.CreatedAt && nativeOptions.withStacked;
      this.exclusions = exclusions ?? (recent ? { albumIds: [], rules: [] } : undefined);
    }
    this.#mapOrder = undefined;
    if (nativeOptions.shuffleSeed !== undefined) {
      if (nativeOptions.assetFilter) this.#mapOrder = shuffle([...nativeOptions.assetFilter]);
      const first = this.#randomGroup(0, 0);
      // 首屏由初始化任务负责，离开视口时不能让未执行的月加载器清空首屏。
      first.loader = undefined;
      this.months = [first];
      await this.#loadRandomGroup(first, signal);
      first.isLoaded = true;
      return;
    }
    const timebuckets = this.exclusions
      ? await postTimeline('buckets', nativeOptions, this.exclusions, signal)
      : await getTimeBuckets({
          ...authManager.params,
          ...nativeOptions,
        });

    // 切换排序后，旧的按月请求可能晚于随机首屏返回。
    if (signal.aborted) return;
    this.months = timebuckets.map((timeBucket) => {
      const date = new SvelteDate(timeBucket.timeBucket);
      return new TimelineMonth(
        this,
        { year: date.getUTCFullYear(), month: date.getUTCMonth() + 1 },
        timeBucket.count,
        false,
        this.#options.order,
        this.#options.orderBy,
      );
    });
    this.albumAssets.clear();
    this.albumStackAssetIds.clear();
    this.updateViewportGeometry(false);
  }

  async updateOptions(options: TimelineManagerOptions, force = false) {
    if (options.deferInit) {
      return;
    }
    if (!force && this.#options !== TimelineManager.#INIT_OPTIONS && isEqual(this.#options, options)) {
      return;
    }

    this.suspendTransitions = true;
    try {
      await this.initTask.reset();
      await this.#init(options);
      this.updateViewportGeometry(false);
      this.#createScrubberMonths();
    } finally {
      this.suspendTransitions = false;
    }
  }

  async #init(options: TimelineManagerOptions) {
    for (const month of this.months) if (month.random) month.cancel();
    this.sceneStacks.reset();
    this.isInitialized = false;
    this.months = [];
    this.albumAssets.clear();
    this.albumStackAssetIds.clear();
    await this.initTask.execute(async (signal) => {
      this.#options = options;
      await this.#initializeTimelineMonths(signal);
    }, true);
  }

  public override destroy() {
    this.#refreshExcluded.cancel();
    for (const month of this.months) if (month.random) month.cancel();
    this.disconnect();
    this.isInitialized = false;

    for (const unsubscribe of this.#unsubscribes) {
      unsubscribe();
    }

    super.destroy();
  }

  async updateViewport(viewport: Viewport) {
    if (viewport.height === 0 && viewport.width === 0) {
      return;
    }

    if (this.viewportHeight === viewport.height && this.viewportWidth === viewport.width) {
      return;
    }

    if (!this.initTask.executed) {
      await (this.initTask.loading ? this.initTask.waitUntilCompletion() : this.#init(this.#options));
    }

    const changedWidth = viewport.width !== this.viewportWidth;
    this.viewportHeight = viewport.height;
    this.viewportWidth = viewport.width;
    this.updateViewportGeometry(changedWidth);
  }

  protected override updateViewportGeometry(changedWidth: boolean) {
    if (!this.isInitialized || this.hasEmptyViewport) {
      return;
    }
    for (const month of this.months) {
      updateGeometry(this, month, { invalidateHeight: changedWidth });
    }
    this.updateViewportProximities();
    if (changedWidth) {
      this.#createScrubberMonths();
    }
  }

  #createScrubberMonths() {
    this.scrubberMonths = this.months.map((month) => ({
      assetCount: month.assetsCount,
      year: month.yearMonth.year,
      month: month.yearMonth.month,
      title: month.title,
      height: month.height,
    }));
    this.scrubberTimelineHeight = this.totalViewerHeight;
  }

  async loadTimelineMonth(yearMonth: TimelineYearMonth, options?: { cancelable: boolean }): Promise<void> {
    const cancelable = options?.cancelable ?? true;
    const timelineMonth = getTimelineMonthByDate(this, yearMonth);
    if (!timelineMonth) {
      return;
    }

    if (!timelineMonth.loader || timelineMonth.loader.executed) {
      return;
    }

    const executionStatus = await timelineMonth.loader?.execute(async (signal: AbortSignal) => {
      if (timelineMonth.random) await this.#loadRandomGroup(timelineMonth, signal);
      else await loadFromTimeBuckets(this, timelineMonth, this.#options, signal);
    }, cancelable);
    if (executionStatus === 'LOADED' && this.months.includes(timelineMonth)) {
      updateGeometry(this, timelineMonth, { invalidateHeight: false });
      this.updateViewportProximities();
    }
  }

  upsertAssets(assets: TimelineAsset[]) {
    if (this.exclusions) {
      this.#refreshExcluded();
      return;
    }
    this.sceneStacks.invalidate(assets.map((asset) => asset.id));
    const notUpdated = this.#updateAssets(assets);
    const notExcluded = notUpdated.filter((asset) => !this.isExcluded(asset));
    this.addAssetsUpsertSegments([...notExcluded]);
  }

  upsertAssetsFromLiveEvent(assets: TimelineAsset[]) {
    if (this.exclusions) {
      this.#refreshExcluded();
      return;
    }
    this.sceneStacks.invalidate(assets.map((asset) => asset.id));
    const notUpdated = this.#updateAssets(assets);
    const insertable = notUpdated.filter((asset) => this.canInsertAssetFromLiveEvent(asset));
    this.addAssetsUpsertSegments(insertable);
  }

  async findTimelineMonthForAsset(asset: AssetDescriptor | AssetResponseDto) {
    if (!this.isInitialized) {
      await this.initTask.waitUntilExecution();
    }

    const { id } = asset;
    let { timelineMonth } = findTimelineMonthForAssetUtil(this, id) ?? {};
    if (timelineMonth) {
      return timelineMonth;
    }

    const response = isAssetResponseDto(asset)
      ? asset
      : await getAssetInfo({ ...authManager.params, id }).catch(() => null);
    if (!response) {
      return;
    }

    const timelineAsset = toTimelineAsset(response);
    if (this.isExcluded(timelineAsset)) {
      return;
    }

    timelineMonth = await this.#loadTimelineMonthAtTime(
      getOrderingDate(timelineAsset, this.#options.orderBy || AssetOrderBy.TakenAt),
      { cancelable: false },
    );
    if (timelineMonth?.findAssetById({ id })) {
      return timelineMonth;
    }
  }

  async #loadTimelineMonthAtTime(yearMonth: TimelineYearMonth, options?: { cancelable: boolean }) {
    await this.loadTimelineMonth(yearMonth, options);
    return getTimelineMonthByDate(this, yearMonth);
  }

  getTimelineMonthByAssetId(assetId: string) {
    const timelineMonthInfo = findTimelineMonthForAssetUtil(this, assetId);
    return timelineMonthInfo?.timelineMonth;
  }

  // note: the `index` input is expected to be in the range [0, assetCount). This
  // value can be passed to make the method deterministic, which is mainly useful
  // for testing.
  async getRandomAsset(index?: number): Promise<TimelineAsset | undefined> {
    const randomAssetIndex = index ?? Math.floor(Math.random() * this.assetCount);

    let accumulatedCount = 0;

    let randomMonth: TimelineMonth | undefined = undefined;
    for (const month of this.months) {
      if (randomAssetIndex < accumulatedCount + month.assetsCount) {
        randomMonth = month;
        break;
      }

      accumulatedCount += month.assetsCount;
    }
    if (!randomMonth) {
      return;
    }
    await this.loadTimelineMonth(randomMonth.yearMonth, { cancelable: false });

    let randomDay: TimelineDay | undefined = undefined;
    for (const day of randomMonth.timelineDays) {
      if (randomAssetIndex < accumulatedCount + day.viewerAssets.length) {
        randomDay = day;
        break;
      }

      accumulatedCount += day.viewerAssets.length;
    }
    if (!randomDay) {
      return;
    }

    return randomDay.viewerAssets[randomAssetIndex - accumulatedCount].asset;
  }

  /** Executes callback on assets, handling moves between groups and removals due to filter criteria. */
  update(ids: string[], callback: (asset: TimelineAsset) => void) {
    this.sceneStacks.invalidate(ids);
    // eslint-disable-next-line svelte/prefer-svelte-reactivity
    return this.#runAssetCallback(new Set(ids), callback);
  }

  removeAssets(ids: string[]) {
    this.sceneStacks.invalidate(ids);
    return this.hideSceneAssets(ids);
  }

  /** @param ids 仅从显示移除的行；不代表真实资产变化，不使相似分组失效。@returns 未加载的ID。 */
  hideSceneAssets(ids: string[]) {
    // eslint-disable-next-line svelte/prefer-svelte-reactivity
    const result = this.#runAssetCallback(new Set(ids), () => ({ remove: true }));
    return [...result.notUpdated];
  }

  protected upsertSegmentForAsset(asset: TimelineAsset) {
    if (this.months[0]?.random) return this.months[0];
    const dateTime = getOrderingDate(asset, this.#options.orderBy || AssetOrderBy.TakenAt);
    let month = getTimelineMonthByDate(this, dateTime);

    if (!month) {
      month = new TimelineMonth(this, dateTime, 1, true, this.#options.order, this.#options.orderBy);
      this.months.push(month);
    }
    return month;
  }

  /**
  Adds assets to existing segments, creating new segments as needed.
  
  This is an internal method that assumes the provided assets are not already
  present in the timeline. For updating existing assets, use updateAssetOperation().
  */
  protected addAssetsUpsertSegments(assets: TimelineAsset[]) {
    if (assets.length === 0) {
      return;
    }
    const context = new GroupInsertionCache();
    const monthCount = this.months.length;
    for (const asset of assets) {
      this.upsertSegmentForAsset(asset).addTimelineAsset(asset, context);
    }
    if (this.months.length !== monthCount) {
      this.postCreateSegments();
    }
    this.postUpsert(context);
  }

  #updateAssets(assets: TimelineAsset[]) {
    // eslint-disable-next-line svelte/prefer-svelte-reactivity
    const cache = new Map<string, TimelineAsset>(assets.map((asset) => [asset.id, asset]));
    // eslint-disable-next-line svelte/prefer-svelte-reactivity
    const idsToUpdate = new Set(cache.keys());
    const result = this.#runAssetCallback(idsToUpdate, (asset) => void updateObject(asset, cache.get(asset.id)));
    const notUpdated: TimelineAsset[] = Array.from(result.notUpdated, (assetId) => cache.get(assetId)!);
    return notUpdated;
  }

  #runAssetCallback(ids: Set<string>, callback: (asset: TimelineAsset) => void | { remove?: boolean }) {
    if (ids.size === 0) {
      // eslint-disable-next-line svelte/prefer-svelte-reactivity
      return { updated: new Set<string>(), notUpdated: ids, changedGeometry: false };
    }
    // eslint-disable-next-line svelte/prefer-svelte-reactivity
    const changedTimelineMonths = new Set<TimelineMonth>();
    // eslint-disable-next-line svelte/prefer-svelte-reactivity
    let notUpdated = new Set(ids);
    // eslint-disable-next-line svelte/prefer-svelte-reactivity
    const updated = new Set<string>();
    const assetsToMoveSegments: MoveAsset[][] = [];
    for (const month of this.months) {
      if (notUpdated.size === 0) {
        break;
      }
      const result = month.runAssetCallback(notUpdated, callback);
      if (result.moveAssets.length > 0) {
        assetsToMoveSegments.push(result.moveAssets);
      }
      if (result.changedGeometry) {
        changedTimelineMonths.add(month);
      }
      notUpdated = setDifference(notUpdated, result.processedIds);
      for (const id of result.processedIds) {
        updated.add(id);
      }
    }
    const assetsToAdd = [];
    for (const segment of assetsToMoveSegments) {
      for (const moveAsset of segment) {
        assetsToAdd.push(moveAsset.asset);
      }
    }
    this.addAssetsUpsertSegments(assetsToAdd);
    const changedGeometry = changedTimelineMonths.size > 0;
    for (const month of changedTimelineMonths) {
      updateGeometry(this, month, { invalidateHeight: true });
    }
    if (changedGeometry) {
      this.updateViewportProximities();
    }
    return { updated, notUpdated, changedGeometry };
  }

  squareThumbnails = false;

  override refreshLayout() {
    for (const month of this.months) {
      updateGeometry(this, month, { invalidateHeight: true });
    }
    this.updateViewportProximities();
  }

  getFirstAsset(): TimelineAsset | undefined {
    return this.months[0]?.getFirstAsset();
  }

  async getLaterAsset(
    assetDescriptor: AssetDescriptor | AssetResponseDto,
    interval: 'asset' | 'day' | 'month' | 'year' = 'asset',
  ): Promise<TimelineAsset | undefined> {
    return await getAssetWithOffset(this, assetDescriptor, interval, 'later');
  }

  async getEarlierAsset(
    assetDescriptor: AssetDescriptor | AssetResponseDto,
    interval: 'asset' | 'day' | 'month' | 'year' = 'asset',
  ): Promise<TimelineAsset | undefined> {
    return await getAssetWithOffset(this, assetDescriptor, interval, 'earlier');
  }

  async getClosestAssetToDate(dateTime: TimelineDateTime) {
    let timelineMonth = findTimelineMonthForDate(this, dateTime);
    if (!timelineMonth) {
      // if exact match not found, find closest
      timelineMonth = findClosestTimelineMonthForDate(this.months, dateTime);
      if (!timelineMonth) {
        return;
      }
    }
    await this.loadTimelineMonth(dateTime, { cancelable: false });
    const asset = timelineMonth.findClosest(dateTime);
    if (asset) {
      return asset;
    }
    for await (const asset of this.assetsIterator({ startTimelineMonth: timelineMonth })) {
      return asset;
    }
  }

  async retrieveRange(start: AssetDescriptor, end: AssetDescriptor) {
    return retrieveRangeUtil(this, start, end);
  }

  /** @param asset 待插入或更新的资产。@returns 是否不属于当前时间轴的筛选范围。 */
  isExcluded(asset: TimelineAsset) {
    return (
      // 查询和实时事件必须使用同一媒体范围，避免新上传的视频混入照片页。
      (this.#options.assetType === AssetTypeEnum.Image && !asset.isImage) ||
      (this.#options.assetType === AssetTypeEnum.Video && !asset.isVideo) ||
      isMismatched(this.#options.visibility, asset.visibility) ||
      isMismatched(this.#options.isFavorite, asset.isFavorite) ||
      isMismatched(this.#options.isTrashed, asset.isTrashed) ||
      (this.#options.tagId && asset.tags && !asset.tags.includes(this.#options.tagId)) ||
      (this.#options.assetFilter !== undefined && !this.#options.assetFilter.has(asset.id))
    );
  }

  canInsertAssetFromLiveEvent(asset: TimelineAsset) {
    if (this.isExcluded(asset)) {
      return false;
    }
    if (
      this.#options.shuffleSeed !== undefined ||
      this.#options.albumId ||
      this.#options.personId ||
      this.#options.timelineAlbumId
    ) {
      return false;
    }
    if (this.#options.userId && !this.#options.withPartners && asset.ownerId !== this.#options.userId) {
      return false;
    }
    return true;
  }

  getAssetOrder() {
    return this.#options.order ?? AssetOrder.Desc;
  }

  getOrderBy() {
    return this.#options.orderBy ?? AssetOrderBy.TakenAt;
  }

  protected postCreateSegments(): void {
    this.months.sort((a, b) => {
      return a.yearMonth.year === b.yearMonth.year
        ? b.yearMonth.month - a.yearMonth.month
        : b.yearMonth.year - a.yearMonth.year;
    });
  }

  protected postUpsert(context: GroupInsertionCache): void {
    for (const group of context.existingTimelineDays) {
      group.sortAssets(this.#options.order);
    }

    for (const timelineMonth of context.bucketsWithNewTimelineDays) {
      timelineMonth.sortTimelineDays();
    }

    for (const month of context.updatedBuckets) {
      month.sortTimelineDays();
      updateGeometry(this, month, { invalidateHeight: true });
    }
    this.updateViewportProximities();
  }
}
