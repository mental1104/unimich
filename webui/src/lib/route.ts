import { OpenQueryParam, type SharedLinkTab } from '#lib/constants.ts';
import type { ResearchQuery } from '#lib/queries/photography.query.ts';
import { IntegrityReport, QueueName, getBaseUrl, type MetadataSearchDto, type SmartSearchDto } from '@immich/sdk';
import { omitBy } from 'lodash-es';

const asQueueSlug = (name: QueueName) => {
  return name.replaceAll(/[A-Z]/g, (m) => '-' + m.toLowerCase());
};

export const fromQueueSlug = (slug: string): QueueName | undefined => {
  const name = slug.replaceAll(/-([a-z])/g, (_, c) => c.toUpperCase());
  if (Object.values(QueueName).includes(name as QueueName)) {
    return name as QueueName;
  }
};

type QueryValue = number | string | boolean;
const asQueryString = (params?: Record<string, QueryValue | undefined>) => {
  const items = Object.entries(params ?? {})
    .filter((item): item is [string, QueryValue] => {
      const value = item[1];

      if (value === undefined) {
        return false;
      }

      if (value === null) {
        return false;
      }

      return value !== '';
    })
    .map(([key, value]) => `${encodeURIComponent(key)}=${encodeURIComponent(value)}`);

  return items.length === 0 ? '' : `?${items.join('&')}`;
};

export const Route = {
  // auth
  login: (params?: { continue?: string; autoLaunch?: 0 | 1 }) => '/auth/login' + asQueryString(params),
  logout: (params?: { continue?: string }) => '/auth/logout' + asQueryString(params),
  register: () => '/auth/register',
  changePassword: () => '/auth/change-password',
  onboarding: (params?: { step?: string }) => '/auth/onboarding' + asQueryString(params),
  pinPrompt: (params?: { continue?: string }) => '/auth/pin-prompt' + asQueryString({ continue: params?.continue }),

  // albums
  albums: () => '/albums',
  albumGroups: (params: { folderId?: string; group?: string }) => '/albums' + asQueryString(params),
  albumCategory: (category: string) => '/albums' + asQueryString({ category: category === '' ? 'default' : category }),
  /** 无参数；返回当前用户待整理照片和视频的入口，不改变普通相簿视图。 */
  pendingAlbums: () => '/pending',
  viewAlbum: ({ id }: { id: string }) => `/albums/${id}`,
  viewAlbumAsset: ({ albumId, assetId }: { albumId: string; assetId: string }) =>
    `/albums/${albumId}/photos/${assetId}`,

  // buy
  buy: () => '/buy',

  // explore
  explore: (theme?: string, assetId?: string) =>
    '/explore' + (assetId ? '/photos/' + assetId : '') + asQueryString({ theme }),
  photoSearch: ({ x, y, from, to, filters, selection }: ResearchQuery) =>
    '/search' + asQueryString({ photography: JSON.stringify({ x, y, from, to, filters, selection }) }),
  reviewSearch: (reviewTopic: string) => '/search' + asQueryString({ reviewTopic }),
  themeSearch: (theme: string, assetId?: string) =>
    '/search' + (assetId ? '/photos/' + assetId : '') + asQueryString({ theme }),
  studio: (album?: string, pick = false) => '/studio' + asQueryString({ album, goal: pick ? 'pick' : undefined }),
  photography: (theme?: string) => '/photography' + asQueryString({ theme }),
  places: () => '/places',

  // folders
  folders: (params?: { path?: string }) => '/folders' + asQueryString(params),

  // libraries
  libraries: () => '/admin/library-management',
  newLibrary: () => '/admin/library-management/new',
  viewLibrary: ({ id }: { id: string }) => `/admin/library-management/${id}`,
  editLibrary: ({ id }: { id: string }) => `/admin/library-management/${id}/edit`,

  // maintenance
  maintenanceMode: (params?: { continue?: string }) => '/maintenance' + asQueryString(params),

  // map
  map: (point?: { zoom: number; lat: number; lng: number }) =>
    '/map' + (point ? `#${point.zoom}/${point.lat}/${point.lng}` : ''),

  // memories
  memories: (params?: { isSaved?: boolean }) => '/memories' + asQueryString(params),
  viewMemory: ({ id, ...params }: { id: string; assetId?: string; isSaved?: boolean }) =>
    `/memories/${id}` + asQueryString(params),
  viewMemoryAsset: ({ id, assetId, ...params }: { id: string; assetId: string; isSaved?: boolean }) =>
    `/memories/${id}/photos/${assetId}` + asQueryString({ assetId, ...params }),

  // partners
  viewPartner: ({ id }: { id: string }) => `/partners/${id}`,

  // people
  people: () => '/people',
  peopleGraph: () => '/people/graph',
  managePeople: (hiddenOnly = false) => '/people/manage' + (hiddenOnly ? '?isHidden=true' : ''),
  ignoredPeople: () => '/people?peopleSort=ignored',
  viewPerson: (
    { id }: { id: string },
    params?: { previousRoute?: string; action?: 'merge'; ratings?: string | undefined },
  ) => `/people/${id}` + asQueryString(params),

  // photos
  /** 无参数；返回独立随机照片入口。 */
  randomPhotos: () => '/random',
  /** 无参数；返回只展示视频的时间轴入口。 */
  videos: () => '/videos',
  photos: (params?: { at?: string; locate?: 'photo' | 'archive' | 'video' }) => '/photos' + asQueryString(params),
  viewAsset: ({ id }: { id: string }, params?: { review?: 'ask' }) => `/photos/${id}` + asQueryString(params),
  /** @param assetId 可选原片 UUID。@returns 工作台索引或该照片的后期历史。 */
  photoEditAdvice: (assetId?: string) => '/photo-edit-advice' + asQueryString({ assetId }),
  archive: () => '/archive',
  favorites: () => '/favorites',
  locked: () => '/locked',
  trash: () => '/trash',
  viewTrashedAsset: ({ id }: { id: string }) => `/trash/photos/${id}`,
  recentlyAdded: () => '/recently-added',

  // search
  /** @param params 可选规则ID；省略时打开首条自有规则。@returns 已保存搜索的照片页URL。 */
  savedSearches: (params?: { ruleId?: string; folderId?: string }) => '/saved-searches' + asQueryString(params),
  search: (dto?: MetadataSearchDto | SmartSearchDto, within?: string) => {
    const metadata = omitBy(dto ?? {}, (value) => value === undefined);
    const query = Object.keys(metadata).length === 0 ? undefined : JSON.stringify(metadata);
    return `/search` + asQueryString({ query, within });
  },

  // sharing
  sharing: () => '/sharing',

  // shared links
  sharedLinks: (params?: { filter?: SharedLinkTab }) => '/shared-links' + asQueryString(params),
  editSharedLink: ({ id }: { id: string }) => `/shared-links/${id}/edit`,
  viewSharedLink: ({ slug, key }: { slug?: string | null; key: string }) =>
    slug ? `/s/${encodeURIComponent(slug)}` : `/share/${key}`,

  // settings
  userSettings: (params?: { isOpen?: OpenQueryParam }) => '/user-settings' + asQueryString(params),

  // system
  systemSettings: (params?: { isOpen?: OpenQueryParam }) => '/admin/system-settings' + asQueryString(params),
  systemStatistics: () => '/admin/server-status',
  systemMaintenance: (params?: { continue?: string }) => '/admin/maintenance' + asQueryString(params),
  systemMaintenanceIntegrityReport: ({ reportType }: { reportType: IntegrityReport }) =>
    `/admin/maintenance/integrity-report/${reportType}`,

  // tags
  tags: (params?: { path?: string }) => '/tags' + asQueryString(params),

  // users
  users: () => '/admin/users',
  newUser: () => `/admin/users/new`,
  viewUser: ({ id }: { id: string }) => `/admin/users/${id}`,
  editUser: ({ id }: { id: string }) => `/admin/users/${id}/edit`,

  // utilities
  utilities: () => '/utilities',
  mediaAiReview: (assetId?: string) => '/utilities/media-ai-review' + asQueryString({ assetId }),
  duplicatesUtility: (params?: { index?: number }) => '/utilities/duplicates' + asQueryString(params),
  largeFileUtility: () => '/utilities/large-files',
  geolocationUtility: () => '/utilities/geolocation',

  // workflows
  workflows: () => '/workflows',
  viewWorkflow: ({ id }: { id: string }) => `/workflows/${id}`,

  // backups
  backups: () => '/admin/backups',
  backupSettings: () => '/admin/backups/settings',
  backupAttempts: () => '/admin/backups/attempts',
  backupSnapshots: () => '/admin/backups/snapshots',

  // queues
  queues: () => '/admin/queues',
  viewQueue: ({ name }: { name: QueueName }) => `/admin/queues/${asQueueSlug(name)}`,

  // continue helper for ensuring same-origin URLs
  continue: (url: string | null, fallback: string): string | URL => {
    const resolved = new URL(url ?? fallback, document.baseURI);

    if (resolved.origin !== location.origin) {
      return fallback;
    }

    return resolved;
  },
};

export const ExternalRoute = {
  docs: () => 'https://docs.immich.app/overview/quick-start',
};

export const ApiRoute = {
  // integrity checks
  integrityReportFile: (reportId: string) => `${getBaseUrl()}/admin/integrity/report/${reportId}/file`,
  integrityReportCsv: (reportType: IntegrityReport) => `${getBaseUrl()}/admin/integrity/report/${reportType}/csv`,
};
