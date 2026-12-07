import { BadRequestException, Injectable } from '@nestjs/common';
import { createHash, randomUUID } from 'node:crypto';
import { OnEvent } from 'src/decorators.js';
import { AssetMapOptions, AssetResponseDto, MapAsset, mapAsset } from 'src/dtos/asset-response.dto.js';
import { AuthDto } from 'src/dtos/auth.dto.js';
import { SystemConfig } from 'src/dtos/config.dto.js';
import { ForkSmartSearchDto } from 'src/dtos/fork-smart-search.dto.js';
import { PersonResponseDto, mapPerson } from 'src/dtos/person.dto.js';
import {
  LargeAssetSearchDto,
  MetadataSearchDto,
  PlacesResponseDto,
  RandomSearchDto,
  SearchFilter,
  SearchPeopleDto,
  SearchPlacesDto,
  SearchResponseDto,
  SearchStatisticsResponseDto,
  SearchSuggestionRequestDto,
  SearchSuggestionType,
  SmartSearchDto,
  StatisticsSearchDto,
  isFullyAlbumConfined,
  isNewShapeRequest,
  mapPlaces,
} from 'src/dtos/search.dto.js';
import { AssetOrder, AssetVisibility, ImmichWorker, Permission } from 'src/enum.js';
import { AssetSearchScope } from 'src/repositories/search.repository.js';
import { BaseService } from 'src/services/base.service.js';
import { requireElevatedPermission } from 'src/utils/access.js';
import { getMyPartnerIds } from 'src/utils/asset.util.js';
import { decodeForkSmartCursor, encodeForkSmartCursor } from 'src/utils/fork-smart-search-cursor.js';
import { isSmartSearchEnabled } from 'src/utils/misc.js';
import { decodeSearchCursor, encodeSearchCursor } from 'src/utils/search-cursor.js';
import { applyLockedVisibilityPolicy, collectFilterIds } from 'src/utils/search-filter.js';
import { TextEmbeddingCache } from 'src/utils/text-embedding-cache.js';

/** 记录被相簿名/分组/大组匹配消费的单一搜索词，其他显式文本条件仍须保留。 */
type AlbumSearchText =
  | { query: string; source: 'legacy'; field: 'description' | 'originalFileName' | 'originalPath' | 'ocr' }
  | {
      query: string;
      source: 'filter';
      field: 'description' | 'originalFileName' | 'originalPath';
      operator: 'like' | 'eq';
    }
  | { query: string; source: 'filter'; field: 'ocr'; operator: 'matches' };

/** 搜索服务复用官方权限与仓库查询；Fork独立入口只扩展其明确声明的分页契约。 */
@Injectable()
export class SearchService extends BaseService {
  private readonly embeddingCache = new TextEmbeddingCache(
    100,
    process.env.IMMICH_FORK_TEXT_EMBEDDING_CACHE_REVISION ?? 'clip-text-v1',
  );
  private readonly persistEmbeddingCache = process.env.IMMICH_FORK_TEXT_EMBEDDING_CACHE_PERSISTENCE === 'true';
  private readonly multilingualSmartSearch = process.env.IMMICH_FORK_MULTILINGUAL_SMART_SEARCH === 'true';
  private embeddingCacheTimer?: NodeJS.Timeout;
  private embeddingCacheFlush?: Promise<void>;

  /** 启动时一次性恢复；数据库不可用时退化为内存缓存，不影响搜索。 */
  @OnEvent({ name: 'AppBootstrap', workers: [ImmichWorker.Api] })
  async restoreEmbeddingCache(): Promise<void> {
    if (!this.persistEmbeddingCache || this.embeddingCacheTimer) {
      return;
    }
    try {
      this.embeddingCache.restore(
        await this.searchRepository.getTextEmbeddingCache(this.embeddingCache.revision, this.embeddingCache.capacity),
      );
    } catch {
      this.logger.warn('Text embedding cache restore failed; continuing with memory cache');
    }
    this.embeddingCacheTimer = setInterval(() => void this.flushEmbeddingCache(), 5 * 60_000);
    this.embeddingCacheTimer.unref();
  }

  /** 退出时停止定时器并尽力保存；缓存丢失只影响下一次编码开销。 */
  @OnEvent({ name: 'AppShutdown', workers: [ImmichWorker.Api] })
  async stopEmbeddingCache(): Promise<void> {
    clearInterval(this.embeddingCacheTimer);
    this.embeddingCacheTimer = undefined;
    await this.embeddingCacheFlush;
    await this.flushEmbeddingCache();
  }

  /** @returns 合并重叠刷新后的保存任务；所有数据库操作均发生在查询路径之外。 */
  async flushEmbeddingCache(): Promise<void> {
    if (!this.persistEmbeddingCache) {
      return;
    }
    if (this.embeddingCacheFlush) {
      return this.embeddingCacheFlush;
    }
    const rows = this.embeddingCache.snapshot();
    if (rows.length === 0) {
      return;
    }
    this.embeddingCacheFlush = this.searchRepository.saveTextEmbeddingCache(rows).catch(() => {
      this.logger.warn('Text embedding cache snapshot failed; retaining memory cache');
    });
    try {
      await this.embeddingCacheFlush;
    } finally {
      this.embeddingCacheFlush = undefined;
    }
  }

  async searchPerson(auth: AuthDto, dto: SearchPeopleDto): Promise<PersonResponseDto[]> {
    const people = await this.personRepository.getByName(auth.user.id, dto.name, { withHidden: dto.withHidden });
    return people.map((person) => mapPerson(person));
  }

  async searchPlaces(dto: SearchPlacesDto): Promise<PlacesResponseDto[]> {
    const places = await this.searchRepository.searchPlaces(dto.name);
    return places.map((place) => mapPlaces(place));
  }

  async getExploreData(auth: AuthDto) {
    const options = { maxFields: 12, minAssetsPerField: 5 };

    const cities = await this.assetRepository.getAssetIdByCity(auth.user.id, options);
    const cityAssets = await this.assetRepository.getByIdsWithAllRelationsButStacks(
      cities.items.map(({ data }) => data),
      auth.user.id,
    );
    const cityItems = cityAssets.map((asset) => ({ value: asset.exifInfo!.city!, data: mapAsset(asset, { auth }) }));

    const recents = await this.assetRepository.getRecentlyCreatedAssetIds(auth.user.id, options.maxFields);
    const recentAssets = await this.assetRepository.getByIdsWithAllRelationsButStacks(
      recents.items.map((item) => item.data),
      auth.user.id,
    );
    const recentItems = recentAssets.map((asset) => ({
      value: asset.createdAt.toISOString(),
      data: mapAsset(asset, { auth }),
    }));

    return [
      { fieldName: cities.fieldName, items: cityItems },
      { fieldName: recents.fieldName, items: recentItems },
    ];
  }

  async searchMetadata(auth: AuthDto, dto: MetadataSearchDto): Promise<SearchResponseDto> {
    const albumSearch = this.getAlbumSearchQuery(dto);
    if (albumSearch && !auth.sharedLink && !dto.albumIds?.length && !dto.filter?.albumIds) {
      const albumIds = await this.albumRepository.searchIdsByText(auth.user.id, albumSearch.query);
      if (albumIds.length > 0) {
        return this.searchAlbumAssets(
          auth,
          this.consumeAlbumSearchText(dto, albumSearch),
          albumIds,
          `${auth.user.id}:${albumSearch.query}`,
        );
      }
    }

    if (isNewShapeRequest(dto)) {
      return this.searchMetadataV3(auth, dto);
    }

    if (dto.visibility === AssetVisibility.Locked) {
      requireElevatedPermission(auth);
    }

    let checksum: Buffer | undefined;
    if (dto.checksum) {
      const encoding = dto.checksum.length === 28 ? 'base64' : 'hex';
      checksum = Buffer.from(dto.checksum, encoding);
    }

    let userIds: string[] | undefined;

    if (dto.albumIds && dto.albumIds.length > 0) {
      await this.requireAccess({ auth, ids: dto.albumIds, permission: Permission.AlbumRead });
    } else if (auth.sharedLink) {
      throw new BadRequestException('Shared link access is only allowed in combination with an albumIds filter');
    } else {
      userIds = await this.getUserIdsToSearch(auth, dto.visibility);
    }

    const page = dto.page ?? 1;
    const size = dto.size;

    const { hasNextPage, items } = await this.searchRepository.searchMetadata(
      { page, size },
      {
        ...dto,
        checksum,
        visibility: dto.visibility ?? (auth.session?.hasElevatedPermission ? undefined : 'not-locked'),
        userIds,
        viewingUserId: auth.user.id,
        orderDirection: dto.order ?? AssetOrder.Desc,
      },
    );

    return this.mapResponse(items, { auth }, { nextPage: hasNextPage ? (page + 1).toString() : null });
  }

  async searchStatistics(auth: AuthDto, dto: StatisticsSearchDto): Promise<SearchStatisticsResponseDto> {
    if (isNewShapeRequest(dto)) {
      return this.searchStatisticsV3(auth, dto);
    }

    const userIds = await this.getUserIdsToSearch(auth, dto.visibility);
    if (dto.visibility === AssetVisibility.Locked) {
      requireElevatedPermission(auth);
    }

    return await this.searchRepository.searchStatistics({
      ...dto,
      visibility: dto.visibility ?? (auth.session?.hasElevatedPermission ? undefined : 'not-locked'),
      userIds,
      viewingUserId: auth.user.id,
    });
  }

  async searchRandom(auth: AuthDto, dto: RandomSearchDto): Promise<AssetResponseDto[]> {
    if (isNewShapeRequest(dto)) {
      return this.searchRandomV3(auth, dto);
    }

    if (dto.visibility === AssetVisibility.Locked) {
      requireElevatedPermission(auth);
    }

    const userIds = await this.getUserIdsToSearch(auth, dto.visibility);
    const items = await this.searchRepository.searchRandom(dto.size, {
      ...dto,
      visibility: dto.visibility ?? (auth.session?.hasElevatedPermission ? undefined : 'not-locked'),
      userIds,
      viewingUserId: auth.user.id,
    });
    return items.map((item) => mapAsset(item, { auth }));
  }

  async searchLargeAssets(auth: AuthDto, dto: LargeAssetSearchDto): Promise<AssetResponseDto[]> {
    if (dto.visibility === AssetVisibility.Locked) {
      requireElevatedPermission(auth);
    }

    const userIds = await this.getUserIdsToSearch(auth, dto.visibility);
    const items = await this.searchRepository.searchLargeAssets(dto.size, {
      ...dto,
      visibility: dto.visibility ?? (auth.session?.hasElevatedPermission ? undefined : 'not-locked'),
      userIds,
      viewingUserId: auth.user.id,
    });
    return items.map((item) => mapAsset(item, { auth }));
  }

  /** @param auth 官方调用身份。@param dto 原官方DTO。@returns 保持既有页码/无排名游标语义的结果。 */
  async searchSmart(auth: AuthDto, dto: SmartSearchDto): Promise<SearchResponseDto> {
    return this.dispatchSmartSearch(auth, dto);
  }

  /** @param auth 当前账号身份。@param dto Fork结构化请求。@returns 与账号/模型/完整条件绑定的一页；游标不作为授权凭据。 */
  async searchForkSmart(auth: AuthDto, dto: ForkSmartSearchDto): Promise<SearchResponseDto> {
    const { machineLearning } = await this.getConfig({ withCache: false });
    // Fork默认排除回收站；显式trashedAt条件可选回收时间范围，官方结构化默认值不受影响。
    const filter: SearchFilter = { trashedAt: { eq: null }, ...dto.filter };
    // 摘要只检测分页上下文变化，不授予权限；后续调度仍重新检查访问范围。
    const fingerprint = createHash('sha256')
      .update(
        JSON.stringify([
          auth.user.id,
          auth.session?.hasElevatedPermission ?? false,
          machineLearning.clip.modelName,
          dto.query,
          dto.queryAssetId,
          dto.language,
          filter,
          dto.size,
          dto.withExif,
        ]),
      )
      .digest('hex');
    const offset = decodeForkSmartCursor(dto.cursor, fingerprint);
    const response = await this.dispatchSmartSearch(
      auth,
      {
        ...dto,
        filter,
        cursor: offset === 0 ? undefined : encodeSearchCursor(offset),
      },
      true,
    );
    // 复用各实际查询分支的终态；只包装真实存在的下一页，不根据结果数量猜测。
    if (response.assets.nextCursor) {
      response.assets.nextCursor = encodeForkSmartCursor(
        decodeSearchCursor(response.assets.nextCursor).offset,
        fingerprint,
      );
    }
    return response;
  }

  /** @param auth 当前身份。@param dto 原查询及可选内部offset游标。@param rankedPagination 仅Fork入口启用排名续页。@returns 原中文/目录/向量分支结果，官方入口行为保持不变。 */
  private async dispatchSmartSearch(
    auth: AuthDto,
    dto: SmartSearchDto & { cursor?: string },
    rankedPagination = false,
  ): Promise<SearchResponseDto> {
    dto = this.applyExifNumericSearch(dto);
    const { machineLearning } = await this.getConfig({ withCache: false });
    // 仅在明确启用且当前为已验收的多语言模型时，让描述词进入向量检索；旧模型保留原分流。
    const useMultilingualVectors =
      this.multilingualSmartSearch &&
      machineLearning.clip.modelName === 'nllb-clip-base-siglip__v1' &&
      isSmartSearchEnabled(machineLearning);
    const searchTraceId = dto.query ? randomUUID() : undefined;
    if (searchTraceId) {
      this.logger.log(
        `[GlobalSearch:${searchTraceId}] start endpoint=smart queryLength=${dto.query!.length} chinese=${/\p{Script=Han}/u.test(dto.query!)} shape=${isNewShapeRequest(dto) ? 'v3' : 'legacy'}`,
      );
    }

    if (
      !useMultilingualVectors &&
      dto.query &&
      !dto.queryAssetId &&
      !auth.sharedLink &&
      !dto.albumIds?.length &&
      !dto.filter?.albumIds
    ) {
      const albumIds = await this.albumRepository.searchIdsByText(auth.user.id, dto.query);
      if (searchTraceId) {
        this.logger.log(`[GlobalSearch:${searchTraceId}] album-match count=${albumIds.length}`);
      }
      if (albumIds.length > 0) {
        const albumDto = {
          ...dto,
          query: undefined,
          queryAssetId: undefined,
        } as MetadataSearchDto;
        const response = await this.searchAlbumAssets(auth, albumDto, albumIds, `${auth.user.id}:${dto.query}`);
        if (searchTraceId) {
          this.logger.log(
            `[GlobalSearch:${searchTraceId}] complete mode=album-assets albums=${albumIds.length} assets=${response.assets.count} nextPage=${response.assets.nextPage ?? 'none'} nextCursor=${response.assets.nextCursor ? 'available' : 'none'}`,
          );
        }
        return response;
      }
    }

    // 旧模型继续使用文字描述回退；多语言模式直接编码原始中文，不经翻译或相册名抢占。
    if (!useMultilingualVectors && dto.query && /\p{Script=Han}/u.test(dto.query) && !dto.queryAssetId) {
      const response = await this.searchRandomMetadataV3(
        auth,
        {
          size: dto.size,
          page: dto.page,
          withExif: dto.withExif,
          ...(rankedPagination && { cursor: dto.cursor }),
        } as MetadataSearchDto,
        this.buildChineseTextSearchFilter(dto),
        `${auth.user.id}:${dto.query}`,
      );
      if (searchTraceId) {
        this.logger.log(
          `[GlobalSearch:${searchTraceId}] complete mode=chinese-metadata assets=${response.assets.count} nextPage=${response.assets.nextPage ?? 'none'} nextCursor=${response.assets.nextCursor ? 'available' : 'none'}`,
        );
      }
      return response;
    }

    // 只输入 EXIF 条件时无需计算 CLIP 向量，按时间顺序返回所有符合条件的照片。
    if (!dto.query && !dto.queryAssetId && dto.filter) {
      return this.searchMetadataV3(auth, dto as MetadataSearchDto);
    }

    if (isNewShapeRequest(dto)) {
      if (searchTraceId) {
        this.logger.log(`[GlobalSearch:${searchTraceId}] continue mode=smart-v3`);
      }
      return this.searchSmartV3(auth, dto, rankedPagination);
    }

    if (dto.visibility === AssetVisibility.Locked) {
      requireElevatedPermission(auth);
    }

    if (!isSmartSearchEnabled(machineLearning)) {
      if (searchTraceId) {
        this.logger.warn(`[GlobalSearch:${searchTraceId}] rejected reason=smart-search-disabled`);
      }
      throw new BadRequestException('Smart search is not enabled');
    }

    const userIds = this.getUserIdsToSearch(auth, dto.visibility);
    const embedding = await this.resolveEmbedding(auth, dto, machineLearning);
    const page = dto.page ?? 1;
    const size = dto.size;
    const { hasNextPage, items } = await this.searchRepository.searchSmart(
      { page, size },
      {
        ...dto,
        userIds: await userIds,
        viewingUserId: auth.user.id,
        embedding,
        textQuery: dto.query,
        visibility: dto.visibility ?? (auth.session?.hasElevatedPermission ? undefined : 'not-locked'),
      },
    );

    const response = this.mapResponse(items, { auth }, { nextPage: hasNextPage ? (page + 1).toString() : null });
    if (searchTraceId) {
      this.logger.log(`[GlobalSearch:${searchTraceId}] complete mode=smart-vector assets=${response.assets.count}`);
    }
    return response;
  }

  /** @param dto 原平铺或结构化智能查询。@returns 保留既有筛选的EXIF查询；未提取时不改变原分页形状。 */
  private applyExifNumericSearch(dto: SmartSearchDto): SmartSearchDto {
    if (!dto.query) {
      return dto;
    }

    const filter = { ...dto.filter };
    let hasExifCondition = false;
    let query = dto.query;
    const dimensions: Array<{
      aliases: string;
      field: 'iso' | 'fNumber' | 'focalLength' | 'exposureTime';
      unit?: string;
    }> = [
      { aliases: 'ISO|感光度', field: 'iso' },
      { aliases: '光圈|f[- ]?number|f值', field: 'fNumber' },
      { aliases: '焦段|焦距|focal[- ]?length', field: 'focalLength', unit: '(?:mm|毫米)' },
      { aliases: '快门速度|快门|shutter', field: 'exposureTime', unit: '(?:s|秒)' },
    ];

    for (const { aliases, field, unit = '' } of dimensions) {
      const pattern = new RegExp(
        String.raw`(?:${aliases})\s*(大于等于|小于等于|大于|小于|等于|>=|<=|>|<|=|≥|≤)\s*(\d+(?:\.\d+)?(?:\s*\/\s*\d+(?:\.\d+)?)?)(?:\s*${unit})?`,
        'giu',
      );
      query = query.replace(pattern, (_match, operator: string, rawValue: string) => {
        const parts = rawValue.split('/').map((part) => Number(part.trim()));
        const value = parts.length === 2 ? parts[0] / parts[1] : parts[0];
        const key = (
          {
            '>': 'gt',
            大于: 'gt',
            '>=': 'gte',
            '≥': 'gte',
            大于等于: 'gte',
            '<': 'lt',
            小于: 'lt',
            '<=': 'lte',
            '≤': 'lte',
            小于等于: 'lte',
            '=': 'eq',
            等于: 'eq',
          } as const
        )[operator as '>' | '>=' | '≥' | '<' | '<=' | '≤' | '=' | '大于' | '大于等于' | '小于' | '小于等于' | '等于'];
        if (!key || !Number.isFinite(value) || (parts.length === 2 && parts[1] === 0)) {
          return _match;
        }
        hasExifCondition = true;
        filter[field] = { ...filter[field], [key]: value } as never;
        return ' ';
      });
    }

    // 只有真正提取EXIF时才转换平铺筛选；普通文字保持旧式分页，归档/人物等条件不能丢失。
    return {
      ...dto,
      query: query.trim() || undefined,
      filter: hasExifCondition ? { ...this.buildSmartSearchFilter(dto), ...filter } : dto.filter,
    };
  }

  private buildChineseTextSearchFilter(dto: SmartSearchDto): SearchFilter {
    const filter = this.buildSmartSearchFilter(dto);
    const query = dto.query!;

    const textBranches: SearchFilter[] = [
      { description: { like: query } },
      { originalFileName: { like: query } },
      { originalPath: { like: query } },
      { ocr: { matches: query } },
      { city: { like: query } },
      { state: { like: query } },
      { country: { like: query } },
    ];
    const existingBranches = filter.or ?? [];
    filter.or =
      existingBranches.length > 0
        ? existingBranches.flatMap((branch) => textBranches.map((textBranch) => ({ ...branch, ...textBranch })))
        : textBranches;

    return filter;
  }

  /** @param dto 当前智能查询。@returns 原结构化条件或已支持的基础平铺转换；只构造过滤，不执行查询。 */
  private buildSmartSearchFilter(dto: SmartSearchDto): SearchFilter {
    const filter: SearchFilter = { ...dto.filter };
    if (dto.filter) {
      return filter;
    }

    // 与旧式查询的withDeleted默认规则一致；结构化调用的范围仍由其原filter决定。
    if (dto.trashedAfter || dto.trashedBefore) {
      filter.trashedAt = { gte: dto.trashedAfter, lte: dto.trashedBefore };
    } else if (!dto.withDeleted && !dto.isOffline) {
      filter.trashedAt = { eq: null };
    }
    if (dto.isOffline !== undefined) filter.isOffline = { eq: dto.isOffline };
    if (dto.visibility) filter.visibility = { eq: dto.visibility };
    if (dto.type) filter.type = { eq: dto.type };
    if (dto.isFavorite !== undefined) filter.isFavorite = { eq: dto.isFavorite };
    if (dto.isNotInAlbum) filter.hasAlbums = { eq: false };
    if (dto.rating !== undefined) filter.rating = { eq: dto.rating };
    if (dto.city) filter.city = { eq: dto.city };
    if (dto.state) filter.state = { eq: dto.state };
    if (dto.country) filter.country = { eq: dto.country };
    if (dto.make) filter.make = { eq: dto.make };
    if (dto.model) filter.model = { eq: dto.model };
    if (dto.lensModel !== undefined) filter.lensModel = { eq: dto.lensModel };
    if (dto.takenAfter || dto.takenBefore) {
      filter.takenAt = { gte: dto.takenAfter, lte: dto.takenBefore };
    }
    if (dto.personIds?.length) filter.personIds = { any: dto.personIds };
    if (dto.tagIds?.length) filter.tagIds = { any: dto.tagIds };
    return filter;
  }

  /** @param dto 官方平铺或结构化请求。@returns 首个可作为目录名称搜索的文本条件及其准确来源。 */
  private getAlbumSearchQuery(dto: MetadataSearchDto): AlbumSearchText | undefined {
    for (const field of ['description', 'originalFileName', 'originalPath', 'ocr'] as const) {
      const query = dto[field];
      if (query) return { query, source: 'legacy', field };
    }
    for (const field of ['description', 'originalFileName', 'originalPath'] as const) {
      for (const operator of ['like', 'eq'] as const) {
        const query = dto.filter?.[field]?.[operator];
        if (query) return { query, source: 'filter', field, operator };
      }
    }
    const query = dto.filter?.ocr?.matches;
    if (query) return { query, source: 'filter', field: 'ocr', operator: 'matches' };
  }

  /** @param dto 原始请求。@param text 已命中目录的单一搜索词。@returns 仅消费该条件，保留日期、类型、人物和额外文本等其他过滤项的新请求。 */
  private consumeAlbumSearchText(dto: MetadataSearchDto, text: AlbumSearchText): MetadataSearchDto {
    if (text.source === 'legacy') return { ...dto, [text.field]: undefined };
    const filter = { ...dto.filter };
    if (text.field === 'ocr') {
      // OCR条件只有必填matches一个成员；消费它后应移除整个节点，不能留下无效空对象。
      filter.ocr = undefined;
    } else {
      const condition = { ...filter[text.field] };
      delete condition[text.operator];
      filter[text.field] = Object.keys(condition).length > 0 ? condition : undefined;
    }
    return { ...dto, filter };
  }

  /** @param auth 当前身份。@param dto 保留其他约束的请求。@param albumIds 目录OR匹配后的可见相簿并集。@param seed 稳定分页种子。@returns 去重且继续遵守权限/过滤条件的相簿资产。 */
  private async searchAlbumAssets(
    auth: AuthDto,
    dto: MetadataSearchDto,
    albumIds: string[],
    seed: string,
  ): Promise<SearchResponseDto> {
    // 目录名称命中不能绕过原搜索入口对锁定资产要求的二次认证。
    if (dto.visibility === AssetVisibility.Locked) {
      requireElevatedPermission(auth);
    }
    if (isNewShapeRequest(dto)) {
      const filter: SearchFilter = { ...dto.filter };
      filter.albumIds = { any: albumIds };

      return this.searchRandomMetadataV3(auth, dto, filter, seed);
    }

    await this.requireAccess({ auth, ids: albumIds, permission: Permission.AlbumRead });

    let checksum: Buffer | undefined;
    if (dto.checksum) {
      const encoding = dto.checksum.length === 28 ? 'base64' : 'hex';
      checksum = Buffer.from(dto.checksum, encoding);
    }

    const { hasNextPage, items } = await this.searchRepository.searchRandomPage(
      { page: dto.page ?? 1, size: dto.size },
      {
        ...dto,
        checksum,
        albumIds: undefined,
        albumIdsAny: albumIds,
        visibility: dto.visibility ?? (auth.session?.hasElevatedPermission ? undefined : 'not-locked'),
        orderDirection: AssetOrder.Desc,
        viewingUserId: auth.user.id,
      },
      seed,
      true,
    );

    const page = dto.page ?? 1;
    return this.mapResponse(items, { auth }, { nextPage: hasNextPage ? (page + 1).toString() : null });
  }

  /** @param auth 查询身份。@param dto 原分页请求。@param filter 已组合筛选。@param seed 稳定排序种子。@returns 普通搜索全部评级的匹配项；推荐评级过滤不适用于显式查询。 */
  private async searchRandomMetadataV3(
    auth: AuthDto,
    dto: MetadataSearchDto,
    filter: SearchFilter,
    seed: string,
  ): Promise<SearchResponseDto> {
    const searchDto = { size: dto.size, filter } as MetadataSearchDto;
    const { filter: resolvedFilter, scope } = await this.resolveSearchScopeV3(auth, searchDto);
    const page = dto.page;
    const offset = page ? (page - 1) * dto.size : decodeSearchCursor(dto.cursor).offset;
    const { hasNextPage, items } = await this.searchRepository.searchRandomPageV3(
      { take: dto.size, skip: offset },
      {
        filter: resolvedFilter,
        withExif: dto.withExif,
        withPeople: dto.withPeople,
        withStacked: dto.withStacked,
      },
      scope,
      seed,
      true,
    );

    return this.mapResponse(
      items,
      { auth },
      page
        ? { nextPage: hasNextPage ? (page + 1).toString() : null }
        : { nextCursor: hasNextPage ? encodeSearchCursor(offset + dto.size) : null },
    );
  }

  async getAssetsByCity(auth: AuthDto): Promise<AssetResponseDto[]> {
    const userIds = await this.getUserIdsToSearch(auth);
    const assets = await this.searchRepository.getAssetsByCity(userIds);
    return assets.map((asset) => mapAsset(asset));
  }

  async getSearchSuggestions(auth: AuthDto, dto: SearchSuggestionRequestDto) {
    const userIds = await this.getUserIdsToSearch(auth);
    const suggestions = await this.getSuggestions(userIds, dto);
    if (dto.includeNull) {
      suggestions.push(null);
    }
    return suggestions;
  }

  private getSuggestions(userIds: string[], dto: SearchSuggestionRequestDto): Promise<Array<string | null>> {
    switch (dto.type) {
      case SearchSuggestionType.COUNTRY: {
        return this.searchRepository.getCountries(userIds);
      }
      case SearchSuggestionType.STATE: {
        return this.searchRepository.getStates(userIds, dto);
      }
      case SearchSuggestionType.CITY: {
        return this.searchRepository.getCities(userIds, dto);
      }
      case SearchSuggestionType.CAMERA_MAKE: {
        return this.searchRepository.getCameraMakes(userIds, dto);
      }
      case SearchSuggestionType.CAMERA_MODEL: {
        return this.searchRepository.getCameraModels(userIds, dto);
      }
      case SearchSuggestionType.CAMERA_LENS_MODEL: {
        return this.searchRepository.getCameraLensModels(userIds, dto);
      }
      default: {
        return Promise.resolve([]);
      }
    }
  }

  private async searchMetadataV3(auth: AuthDto, dto: MetadataSearchDto): Promise<SearchResponseDto> {
    const { filter, scope } = await this.resolveSearchScopeV3(auth, dto);

    const page = dto.page;
    const size = dto.size;
    const offset = page ? (page - 1) * size : decodeSearchCursor(dto.cursor).offset;
    const { hasNextPage, items } = await this.searchRepository.searchMetadataV3(
      { take: size, skip: offset },
      {
        filter,
        withExif: dto.withExif,
        withPeople: dto.withPeople,
        withStacked: dto.withStacked,
        order: dto.orderBy,
      },
      scope,
    );

    return this.mapResponse(
      items,
      { auth },
      page
        ? { nextPage: hasNextPage ? (page + 1).toString() : null }
        : { nextCursor: hasNextPage ? encodeSearchCursor(offset + size) : null },
    );
  }

  private async searchStatisticsV3(auth: AuthDto, dto: StatisticsSearchDto): Promise<SearchStatisticsResponseDto> {
    const { filter, scope } = await this.resolveSearchScopeV3(auth, dto);
    return this.searchRepository.searchStatisticsV3({ filter }, scope);
  }

  private async searchRandomV3(auth: AuthDto, dto: RandomSearchDto): Promise<AssetResponseDto[]> {
    const { filter, scope } = await this.resolveSearchScopeV3(auth, dto);
    const items = await this.searchRepository.searchRandomV3(
      dto.size,
      {
        filter,
        withExif: dto.withExif,
        withPeople: dto.withPeople,
        withStacked: dto.withStacked,
      },
      scope,
    );
    return items.map((item) => mapAsset(item, { auth }));
  }

  /** @param auth 当前身份。@param dto 结构化向量查询。@param rankedPagination 仅独立Fork契约允许offset续页。@returns 相似度/ID排序结果，官方入口仍无排名token。 */
  private async searchSmartV3(
    auth: AuthDto,
    dto: SmartSearchDto & { cursor?: string },
    rankedPagination = false,
  ): Promise<SearchResponseDto> {
    const { machineLearning } = await this.getConfig({ withCache: false });
    if (!isSmartSearchEnabled(machineLearning)) {
      throw new BadRequestException('Smart search is not enabled');
    }

    const [{ filter, scope }, embedding] = await Promise.all([
      this.resolveSearchScopeV3(auth, dto),
      this.resolveEmbedding(auth, dto, machineLearning),
    ]);

    // 官方调用保留既有单页；Fork复用已验证的相似度/ID稳定排序及offset查询基础。
    const offset = rankedPagination ? decodeSearchCursor(dto.cursor).offset : 0;
    const { items, hasNextPage } = await this.searchRepository.searchSmartV3(
      { take: dto.size, ...(rankedPagination && { skip: offset }) },
      { filter, withExif: dto.withExif, embedding, textQuery: dto.query },
      scope,
    );

    return this.mapResponse(
      items,
      { auth },
      {
        nextCursor: rankedPagination && hasNextPage ? encodeSearchCursor(offset + dto.size) : null,
      },
    );
  }

  private async resolveSearchScopeV3(
    auth: AuthDto,
    dto: { filter?: SearchFilter },
  ): Promise<{ filter: SearchFilter; scope: AssetSearchScope }> {
    const filter = dto.filter ?? {};
    const effectiveFilter = applyLockedVisibilityPolicy(auth, filter);

    const fullyConfined = isFullyAlbumConfined(filter);
    // a shared link visitor does not have a universe, so there every branch must be confined
    if (auth.sharedLink && !fullyConfined) {
      throw new BadRequestException('Shared link access is only allowed in combination with an albumIds filter');
    }

    const albumIds = collectFilterIds(filter, 'albumIds');
    const [userIds] = await Promise.all([
      // a fully confined filter searches albums only, so the unused universe can skip the partner lookup
      fullyConfined ? [auth.user.id] : this.getUserIdsToSearch(auth),
      albumIds.length > 0 ? this.requireAccess({ auth, ids: albumIds, permission: Permission.AlbumRead }) : undefined,
    ]);

    return { filter: effectiveFilter, scope: { userIds, lockedOwnerId: auth.user.id, viewingUserId: auth.user.id } };
  }

  private async resolveEmbedding(
    auth: AuthDto,
    dto: SmartSearchDto,
    machineLearning: SystemConfig['machineLearning'],
  ): Promise<string> {
    if (dto.query) {
      const request = { modelName: machineLearning.clip.modelName, query: dto.query, language: dto.language };
      let embedding = this.embeddingCache.get(request);
      if (!embedding) {
        embedding = await this.machineLearningRepository.encodeText(dto.query, {
          modelName: machineLearning.clip.modelName,
          language: dto.language,
        });
        this.embeddingCache.set(request, embedding);
      }
      return embedding;
    }

    if (dto.queryAssetId) {
      await this.requireAccess({ auth, permission: Permission.AssetRead, ids: [dto.queryAssetId] });
      const getEmbeddingResponse = await this.searchRepository.getEmbedding(dto.queryAssetId);
      const assetEmbedding = getEmbeddingResponse?.embedding;
      if (!assetEmbedding) {
        throw new BadRequestException(`Asset ${dto.queryAssetId} has no embedding`);
      }
      return assetEmbedding;
    }

    throw new BadRequestException('Either `query` or `queryAssetId` must be set');
  }

  private async getUserIdsToSearch(auth: AuthDto, visibility?: AssetVisibility): Promise<string[]> {
    // Locked assets are personal. Never include partner IDs, regardless of A's elevated session.
    if (visibility === AssetVisibility.Locked) {
      return [auth.user.id];
    }
    const partnerIds = await getMyPartnerIds({
      userId: auth.user.id,
      repository: this.partnerRepository,
      timelineEnabled: true,
    });
    return [auth.user.id, ...partnerIds];
  }

  private mapResponse(
    assets: MapAsset[],
    options: AssetMapOptions,
    page: { nextPage?: string | null; nextCursor?: string | null } = {},
  ): SearchResponseDto {
    return {
      albums: { total: 0, count: 0, items: [], facets: [] },
      assets: {
        total: assets.length,
        count: assets.length,
        items: assets.map((asset) => mapAsset(asset, { ...options, withStack: true })),
        facets: [],
        nextPage: page.nextPage ?? null,
        nextCursor: page.nextCursor ?? null,
      },
    };
  }
}
