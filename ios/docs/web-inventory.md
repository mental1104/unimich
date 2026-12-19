# Web 页面与数据入口清单

由 ios/Scripts/web-inventory.mjs 生成，Δ 表示相对 12 月 17 日对照基线 b26d22a52 有变化。配合 [原生功能矩阵](web-mobile-parity.md) 使用。
列举页面直接依赖、查询模块的值导出、菜单与组件直接引用的 SDK 名称及 fetch 调用次数。静态文本扫描可能包含未调用的导入，无法解析动态路径、间接调用和服务端权限。所有条目均待运行验收。

## 页面与直接引用

| 页面 | 页面和同名加载器引用的 Svelte 组件或查询 |
| --- | --- |
| Δ `routes/(user)/albums/[[photos=photos]]/[[assetId=id]]/+page.svelte` | AlbumCategories.svelte, AlbumCategoryModal.svelte, AlbumHeadingModal.svelte, AlbumOrganizationModal.svelte, AlbumPhotoLayout.svelte, AlbumViewToggle.svelte, AlbumsControls.svelte, AlbumsList.svelte, EmptyPlaceholder.svelte, RatingFilter.svelte, SavedSearchEditor.svelte, UserPageLayout.svelte, album-category.query.ts, album-sort.query.ts, album.query.ts, search-preset.query.ts, smart-visibility.query.ts |
| Δ `routes/(user)/albums/[albumId=id]/[[photos=photos]]/[[assetId=id]]/+page.svelte` | ActionMenuItem.svelte, ActivityStatus.svelte, ActivityViewer.svelte, AlbumBrowseToolbar.svelte, AlbumDescription.svelte, AlbumMap.svelte, AlbumSummary.svelte, AlbumTags.svelte, AlbumTitle.svelte, AssetSelectControlBar.svelte, ButtonContextMenu.svelte, ChangeDateAction.svelte, ChangeDescriptionAction.svelte, ChangeLocationAction.svelte, ControlAppBar.svelte, DeleteAssetsAction.svelte, DownloadAction.svelte, FavoriteAction.svelte, HeaderActionButton.svelte, MenuOption.svelte, OnEvents.svelte, SelectAllAction.svelte, SetVisibilityAction.svelte, Timeline.svelte, UserAvatar.svelte, UserPageLayout.svelte, album.query.ts, config-user.query.ts |
| `routes/(user)/archive/[[photos=photos]]/[[assetId=id]]/+page.svelte` | AssetSelectControlBar.svelte, ButtonContextMenu.svelte, DeleteAssetsAction.svelte, DownloadAction.svelte, EmptyPlaceholder.svelte, FavoriteAction.svelte, SelectAllAction.svelte, SetVisibilityAction.svelte, Timeline.svelte, UserPageLayout.svelte |
| `routes/(user)/buy/+page.svelte` | PurchaseActivationSuccess.svelte, PurchaseContent.svelte, SupporterBadge.svelte, UserPageLayout.svelte |
| `routes/(user)/explore/[[photos=photos]]/[[assetId=id]]/+page.svelte` | ExploreHome.svelte, Studies.svelte, UserPageLayout.svelte |
| `routes/(user)/favorites/[[photos=photos]]/[[assetId=id]]/+page.svelte` | ActionMenuItem.svelte, AssetSelectControlBar.svelte, ButtonContextMenu.svelte, ChangeDateAction.svelte, ChangeDescriptionAction.svelte, ChangeLocationAction.svelte, DeleteAssetsAction.svelte, DownloadAction.svelte, EmptyPlaceholder.svelte, FavoriteAction.svelte, RatingFilter.svelte, SelectAllAction.svelte, SetVisibilityAction.svelte, Timeline.svelte, UserPageLayout.svelte |
| `routes/(user)/folders/[[photos=photos]]/[[assetId=id]]/+page.svelte` | ActionMenuItem.svelte, AssetSelectControlBar.svelte, ButtonContextMenu.svelte, ChangeDateAction.svelte, ChangeDescriptionAction.svelte, ChangeLocationAction.svelte, DeleteAssetsAction.svelte, DownloadAction.svelte, FavoriteAction.svelte, GalleryViewer.svelte, OnEvents.svelte, SetVisibilityAction.svelte, Sidebar.svelte, SkipLink.svelte, TreeBreadcrumbs.svelte, TreeItemThumbnails.svelte, TreeItems.svelte, UserPageLayout.svelte, view.query.ts |
| `routes/(user)/locked/[[photos=photos]]/[[assetId=id]]/+page.svelte` | AssetSelectControlBar.svelte, ButtonContextMenu.svelte, ChangeDateAction.svelte, ChangeLocationAction.svelte, DeleteAssetsAction.svelte, DownloadAction.svelte, EmptyPlaceholder.svelte, OnEvents.svelte, SelectAllAction.svelte, SetVisibilityAction.svelte, Timeline.svelte, UserPageLayout.svelte |
| `routes/(user)/map/[[photos=photos]]/[[assetId=id]]/+page.svelte` | MapTimelinePanel.svelte, Portal.svelte, RatingFilter.svelte, UserPageLayout.svelte, config-user.query.ts |
| `routes/(user)/memories/+page.svelte` | MemoriesSettingsModal.svelte, MemoryCard.svelte, UserPageLayout.svelte |
| `routes/(user)/memories/[id]/[[photos=photos]]/[[assetId=id]]/+page.svelte` | MemoryViewer.svelte |
| `routes/(user)/partners/[userId]/[[photos=photos]]/[[assetId=id]]/+page.svelte` | AssetSelectControlBar.svelte, ControlAppBar.svelte, DownloadAction.svelte, Timeline.svelte |
| Δ `routes/(user)/pending/[[photos=photos]]/[[assetId=id]]/+page.svelte` | PendingSuggestions.svelte, RatingFilter.svelte, SearchResults.svelte, UserPageLayout.svelte |
| Δ `routes/(user)/people/+page.svelte` | AlbumHeadingModal.svelte, OnEvents.svelte, PeopleCard.svelte, PeopleFilterModal.svelte, PeopleInfiniteScroll.svelte, PeoplePortrait.svelte, PeopleSortSelect.svelte, PeopleTabs.svelte, PersonMergeSuggestionModal.svelte, RatingFilter.svelte, SearchBar.svelte, UserPageLayout.svelte |
| Δ `routes/(user)/people/[personId]/[[photos=photos]]/[[assetId=id]]/+page.svelte` | ActionMenuItem.svelte, AssetSelectControlBar.svelte, ButtonContextMenu.svelte, ChangeDateAction.svelte, ChangeDescriptionAction.svelte, ChangeLocationAction.svelte, ControlAppBar.svelte, DeleteAssetsAction.svelte, DownloadAction.svelte, EditNameInput.svelte, FavoriteAction.svelte, ImageThumbnail.svelte, MenuOption.svelte, MergeFaceSelector.svelte, OnEvents.svelte, PersonEditModal.svelte, PersonIndicator.svelte, PersonMergeSuggestionModal.svelte, PhotoOrder.svelte, RatingFilter.svelte, SelectAllAction.svelte, SetVisibilityAction.svelte, Timeline.svelte, UnmergeFaceSelector.svelte |
| Δ `routes/(user)/people/graph/+page.svelte` | Evidence.svelte, OnEvents.svelte, PeopleTabs.svelte, PersonName.svelte, UserPageLayout.svelte |
| `routes/(user)/people/manage/+page.svelte` | ImageThumbnail.svelte, PeopleInfiniteScroll.svelte, UserPageLayout.svelte |
| `routes/(user)/photo-edit-advice/+page.svelte` | UserPageLayout.svelte |
| `routes/(user)/photography/+page.svelte` | Studies.svelte, UserPageLayout.svelte |
| `routes/(user)/photos/[[assetId=id]]/+page.svelte` | MediaTimeline.svelte |
| `routes/(user)/places/+page.svelte` | NearbyPlace.svelte, PlacesControls.svelte, PlacesList.svelte, SearchBar.svelte, UserPageLayout.svelte |
| `routes/(user)/random/[[photos=photos]]/[[assetId=id]]/+page.svelte` | RandomGallery.svelte, RatingFilter.svelte, UserPageLayout.svelte, search.query.ts |
| `routes/(user)/recently-added/[[photos=photos]]/[[assetId=id]]/+page.svelte` | ActionMenuItem.svelte, AssetSelectControlBar.svelte, ButtonContextMenu.svelte, ChangeDateAction.svelte, ChangeDescriptionAction.svelte, ChangeLocationAction.svelte, DeleteAssetsAction.svelte, DownloadAction.svelte, EmptyPlaceholder.svelte, FavoriteAction.svelte, LinkLivePhotoAction.svelte, SelectAllAction.svelte, SetVisibilityAction.svelte, Timeline.svelte, UserPageLayout.svelte |
| `routes/(user)/s/[slug]/[[photos=photos]]/[[assetId=id]]/+page.svelte` | SharedLinkPage.svelte |
| Δ `routes/(user)/saved-searches/[[photos=photos]]/[[assetId=id]]/+page.svelte` | AlbumBrowseToolbar.svelte, AlbumOptionsModal.svelte, SavedSearchEditor.svelte, SearchResults.svelte, SmartVisibilityToggle.svelte, UserPageLayout.svelte, album.query.ts, search-preset.query.ts |
| `routes/(user)/search/[[photos=photos]]/[[assetId=id]]/+page.svelte` | PhotographyResearch.svelte, ReviewGallery.svelte, SearchResults.svelte, ThemeResults.svelte, UserPageLayout.svelte, album.query.ts, config-user.query.ts, photography.query.ts, search-preset.query.ts |
| `routes/(user)/share/[key]/[[photos=photos]]/[[assetId=id]]/+page.svelte` | SharedLinkPage.svelte |
| `routes/(user)/shared-links/(list)/+page.svelte` | — |
| `routes/(user)/shared-links/(list)/[id]/edit/+page.svelte` | SharedLinkFormFields.svelte, shared-link.query.ts |
| `routes/(user)/sharing/+page.svelte` | AlbumsList.svelte, EmptyPlaceholder.svelte, UserAvatar.svelte, UserPageLayout.svelte, album.query.ts, search-preset.query.ts |
| `routes/(user)/studio/+page.svelte` | AlbumCover.svelte, Session.svelte, UserPageLayout.svelte, album.query.ts, studio.query.ts |
| Δ `routes/(user)/tags/[[photos=photos]]/[[assetId=id]]/+page.svelte` | ActionMenuItem.svelte, AssetSelectControlBar.svelte, ButtonContextMenu.svelte, ChangeDateAction.svelte, ChangeDescriptionAction.svelte, ChangeLocationAction.svelte, DeleteAssetsAction.svelte, DownloadAction.svelte, FavoriteAction.svelte, OnEvents.svelte, SelectAllAction.svelte, SetVisibilityAction.svelte, SkipLink.svelte, TagCatalog.svelte, TagEditModal.svelte, Timeline.svelte, TreeBreadcrumbs.svelte, TreeItemThumbnails.svelte, TreeItems.svelte, UserPageLayout.svelte, UserSidebar.svelte |
| `routes/(user)/trash/[[photos=photos]]/[[assetId=id]]/+page.svelte` | AssetSelectControlBar.svelte, DeleteAssetsAction.svelte, EmptyPlaceholder.svelte, RestoreAction.svelte, SelectAllAction.svelte, Timeline.svelte, UserPageLayout.svelte, config-user.query.ts |
| `routes/(user)/user-settings/+page.svelte` | UserPageLayout.svelte, UserSettingsList.svelte, api-key.query.ts, passkey.query.ts, session.query.ts |
| `routes/(user)/utilities/+page.svelte` | UserPageLayout.svelte, UtilitiesMenu.svelte |
| `routes/(user)/utilities/duplicates/[[photos=photos]]/[[assetId=id]]/+page.svelte` | DuplicatesCompareControl.svelte, LinkToDocs.svelte, ShortcutsModal.svelte, UserPageLayout.svelte, config-user.query.ts |
| `routes/(user)/utilities/geolocation/+page.svelte` | EmptyPlaceholder.svelte, GeolocationPointPickerModal.svelte, GeolocationUpdateConfirmModal.svelte, Timeline.svelte, UserPageLayout.svelte |
| `routes/(user)/utilities/large-files/[[photos=photos]]/[[assetId=id]]/+page.svelte` | LargeAssetData.svelte, OnEvents.svelte, Portal.svelte, UserPageLayout.svelte |
| `routes/(user)/utilities/media-ai-review/+page.svelte` | MediaAiCatalog.svelte, UserPageLayout.svelte, media-ai-review.query.ts |
| `routes/(user)/videos/[[photos=photos]]/[[assetId=id]]/+page.svelte` | MediaTimeline.svelte |
| `routes/(user)/workflows/+page.svelte` | EmptyPlaceholder.svelte, UserPageLayout.svelte, workflow.query.ts |
| `routes/(user)/workflows/[workflowId]/+page.svelte` | WorkflowAddStepModal.svelte, WorkflowEditStepModal.svelte, WorkflowJsonEditor.svelte, WorkflowStepCard.svelte, WorkflowSummary.svelte, WorkflowTriggerPicker.svelte, workflow.query.ts |
| `routes/+page.svelte` | AuthPageLayout.svelte, server-info.query.ts |
| `routes/admin/+page.svelte` | — |
| `routes/admin/backups/+page.svelte` | AdminPageLayout.svelte, HideBackupsReminder.svelte |
| `routes/admin/backups/attempts/+page.svelte` | AdminPageLayout.svelte |
| `routes/admin/backups/settings/+page.svelte` | AdminPageLayout.svelte |
| `routes/admin/backups/snapshots/+page.svelte` | AdminPageLayout.svelte |
| `routes/admin/library-management/(list)/+page.svelte` | — |
| `routes/admin/library-management/(list)/new/+page.svelte` | library.query.ts, user-admin.query.ts |
| `routes/admin/library-management/[id]/+page.svelte` | — |
| `routes/admin/library-management/[id]/edit/+page.svelte` | library.query.ts |
| `routes/admin/maintenance/+page.svelte` | AdminPageLayout.svelte, MaintenanceBackupsList.svelte, OnEvents.svelte, ServerStatisticsCard.svelte, SettingAccordion.svelte |
| `routes/admin/maintenance/integrity-report/[type]/+page.svelte` | AdminPageLayout.svelte, IntegrityReportTableItem.svelte, OnEvents.svelte |
| `routes/admin/queues/+page.svelte` | BreadcrumbActionPage.svelte, PipelinePausePanel.svelte, QueueGraph.svelte, QueuePanel.svelte |
| `routes/admin/queues/[name]/+page.svelte` | BreadcrumbActionPage.svelte, QueueGraph.svelte |
| `routes/admin/server-status/+page.svelte` | AdminPageLayout.svelte, ServerStatisticsPanel.svelte, server-info.query.ts, user-admin.query.ts |
| `routes/admin/system-settings/+page.svelte` | AdminPageLayout.svelte, AuthSettings.svelte, BackupSettings.svelte, FFmpegSettings.svelte, ImageSettings.svelte, IntegrityChecksSettings.svelte, JobSettings.svelte, LibrarySettings.svelte, LoggingSettings.svelte, MachineLearningSettings.svelte, MapSettings.svelte, MetadataSettings.svelte, NewVersionCheckSettings.svelte, NightlyTasksSettings.svelte, NotificationSettings.svelte, SearchBar.svelte, ServerSettings.svelte, SettingAccordion.svelte, StorageTemplateSettings.svelte, ThemeSettings.svelte, TrashSettings.svelte, UserSettings.svelte, config-admin.query.ts |
| `routes/admin/users/(list)/+page.svelte` | — |
| `routes/admin/users/(list)/new/+page.svelte` | config-user.query.ts, server-info.query.ts, user-admin.query.ts |
| `routes/admin/users/[id]/+page.svelte` | — |
| `routes/admin/users/[id]/edit/+page.svelte` | server-info.query.ts, user-admin.query.ts |
| `routes/auth/change-password/+page.svelte` | AuthPageLayout.svelte |
| `routes/auth/login/+page.svelte` | AuthPageLayout.svelte, config-public.query.ts, passkey.query.ts, server-info.query.ts |
| `routes/auth/logout/+page.svelte` | — |
| `routes/auth/onboarding/+page.svelte` | OnboardingBackup.svelte, OnboardingCard.svelte, OnboardingHello.svelte, OnboardingLanguage.svelte, OnboardingMobileApp.svelte, OnboardingServerPrivacy.svelte, OnboardingStorageTemplate.svelte, OnboardingTheme.svelte, OnboardingUserPrivacy.svelte, server-info.query.ts |
| `routes/auth/pin-prompt/+page.svelte` | AuthPageLayout.svelte, PinCodeCreateForm.svelte |
| `routes/auth/register/+page.svelte` | AuthPageLayout.svelte, server-info.query.ts |
| `routes/maintenance/+page.svelte` | AuthPageLayout.svelte, FormatMessage.svelte, MaintenanceRestoreFlow.svelte |

## 查询和写入

| 模块 | 具名导出 |
| --- | --- |
| Δ `lib/queries/album-category.query.ts` | albumCategoriesQueryKey, albumCategoryMutation, getAlbumCategoriesQuery, readAlbumCategories, saveTimelineExclusion, savingExclusions, writeAlbumCategory |
| Δ `lib/queries/album-organization.query.ts` | organizationQuery, saveOrganization |
| Δ `lib/queries/album-sort.query.ts` | getAlbumMediaQuery, getAlbumSortQuery, getSmartAlbumCountQuery |
| `lib/queries/album.query.ts` | addAssetsToAlbumsMutation, addUsersToAlbumMutation, albumsQueryKey, createAlbumMutation, deleteAlbumMutation, getAlbumInfoQuery, getAlbumMapMarkersQuery, getAlbumQuery, getAlbumStatisticsQuery, getAlbumsByAssetQuery, getAllAlbumsQuery, getExploreThemesQuery, getRecentAlbumsQuery, invalidateAlbum, invalidateAlbums, removeAssetFromAlbumMutation, removeUserFromAlbumMutation, updateAlbumInfoMutation, updateAlbumUserMutation |
| `lib/queries/api-key.query.ts` | createApiKeyMutation, deleteApiKeyMutation, getApiKeysQuery, rotateApiKeyMutation, updateApiKeyMutation |
| Δ `lib/queries/asset.query.ts` | getStackPhotoDetails, saveAssetRating |
| `lib/queries/client.ts` | MutationCancelledError, asMutation, createPreloadedQuery, executeMutation, queryClient, readPreloadedQuery |
| Δ `lib/queries/collection.query.ts` | albumMemberIds, albumSearch, collectionLoader, exploreCovers, exploreTopics, latestPhotos, pendingScope, timelineExclusions, withTimelineVisibility |
| `lib/queries/config-admin.query.ts` | getAdminConfigDefaultsQuery, getAdminConfigQuery, updateAdminConfigMutation, updateConcurrencyMutation |
| `lib/queries/config-public.query.ts` | getPublicConfigQuery |
| `lib/queries/config-user.query.ts` | getUserConfigQuery |
| `lib/queries/content-inventory.query.ts` | contentInventoryKey, contentInventoryMutation, getContentInventoryQuery |
| Δ `lib/queries/crop-version.query.ts` | saveCropVersion |
| `lib/queries/face.query.ts` | createFaceMutation, deleteFaceMutation, getFacesQuery, reassignFacesByIdMutation |
| `lib/queries/framing.query.ts` | FramingError, framingKey, framingModes, framingTopics, getScenePairQuery, getSubjectQuery, getSubjectsQuery, lightTypes, mergeFramingPage, portraitGuideQuery, readFramingPage, reviewDetails, saveCorrection, saveSubjectMutation, studioFrameQuery, subjectRoles |
| `lib/queries/geo-fill.query.ts` | GeoFillError, geoFillMutation, getGeoHeatQuery, getGeoOptionsQuery, getGeoPhotosQuery, getGeoReferencesQuery |
| `lib/queries/library.query.ts` | createLibraryMutation, deleteLibraryMutation, getAllLibrariesQuery, getLibraryQuery, getLibraryStatisticsQuery, scanLibraryMutation, updateLibraryMutation |
| `lib/queries/media-ai-review.query.ts` | MediaAiCatalogError, getMediaAiCatalogDetailQuery, getMediaAiCatalogQuery, getMediaAiReviewQuery, mediaAiCatalogKey, mediaAiReviewKey, mediaAiReviewSnapshotUrl |
| `lib/queries/notification.query.ts` | getNotificationsQuery, updateNotificationMutation, updateNotificationsMutation |
| `lib/queries/offline-places.query.ts` | getBoundaries, getCounties, getLandmarks |
| `lib/queries/passkey.query.ts` | createPasskeyMutation, deletePasskeyMutation, loginWithPasskeyMutation, searchPasskeysQuery, updatePasskeyMutation |
| `lib/queries/pending.query.ts` | getReferencesQuery, getRuleSizeQuery, loadPendingGroups, pendingQueryKey, previewRepair, repairMutation |
| `lib/queries/people-directory.ts` | getDirectoryPeople, getManagedPeople, searchDirectoryPeople |
| Δ `lib/queries/people-preferences.ts` | getOrderedPeople, graphPreferences, isIgnoredPerson, isPersonExcluded, loadIgnoredPeople, loadPeopleHeadings, loadPeopleOrder, loadPersonExclusions, movePersonFirst, personExclusionIds, savePeopleHeadings, savePeopleOrder, setIgnoredPeople, setPeopleTimelineExcluded, togglePersonTimeline |
| `lib/queries/photo-versions.svelte.ts` | versionLabel |
| `lib/queries/photography-progress.query.ts` | getPhotographyProgressQuery |
| `lib/queries/photography.query.ts` | bucketLabel, candidatesQuery, gearQuery, getResearchFieldsQuery, getResearchQuery, photographyKey, preferenceMutation, readResearchScene, registerMutation, reportQuery |
| `lib/queries/plugin.query.ts` | searchPluginMethodsQuery, searchPluginTemplatesQuery |
| `lib/queries/portrait.query.ts` | portraitPair, readPortraitTheme |
| `lib/queries/queue.query.ts` | readInitialQueues, scanAllLibrariesMutation |
| `lib/queries/quick-search.ts` | suggest |
| `lib/queries/scene-progress.query.ts` | getSceneProgressQuery, sceneProgressKey |
| `lib/queries/scene-stack.query.ts` | querySceneStacks |
| Δ `lib/queries/search-preset.query.ts` | deleteSmartAlbum, getSearchCatalogQuery, getSearchPresetCoverQuery, getSearchPresetsQuery, moveSmartAlbumsMutation, readSearchPresets, resolveAlbumFolder, searchCatalogQueryKey, searchFolderMoveMutation, searchFolderMutation, searchPresetCoverMutation, searchPresetMoveMutation, searchPresetMutation, searchPresetsQueryKey, writeSearchPreset |
| `lib/queries/search.query.ts` | getRandomPhotosQuery, getX5PanoramaIdsQuery, randomPageSize, searchQueryKey |
| `lib/queries/server-info.query.ts` | getAboutInfoQuery, getServerConfigQuery, getServerStatisticsQuery, getStorageQuery, getVersionHistoryQuery |
| `lib/queries/session.query.ts` | deleteAllSessionsMutation, deleteSessionMutation, getSessionsQuery |
| `lib/queries/shared-link.query.ts` | createSharedLinkMutation, getAllSharedLinksQuery, getSharedLinkQuery, removeSharedLinkAssetsMutation, removeSharedLinkMutation, updateSharedLinkMutation |
| Δ `lib/queries/smart-visibility.query.ts` | setSmartHidden, smartVisibility |
| `lib/queries/studio.query.ts` | studioGroups, studioPhotos |
| Δ `lib/queries/tag-duplicates.query.ts` | compareTagMedia, duplicateTagsQuery |
| Δ `lib/queries/tag-rules.query.ts` | changeRule, getRuleProgressQuery, getRulesQuery, ruleMatches, submitRule |
| Δ `lib/queries/tag-usage.query.ts` | getTagUsageQuery, tagUsageKey |
| Δ `lib/queries/unified-search.query.ts` | UnifiedSearchError, cancelUnifiedSearch, fetchSpeechMatches, fetchUnifiedSearch, semanticFeedback, unifiedTextQuery |
| `lib/queries/user-admin.query.ts` | createUserAdminMutation, deleteUserAdminMutation, getUserAdminQuery, getUserCalendarHeatmapAdminQuery, getUserPreferencesAdminQuery, getUserSessionsAdminQuery, getUserStatisticsAdminQuery, restoreUserAdminMutation, searchUsersAdminQuery, updateUserAdminMutation |
| `lib/queries/version-focus.query.ts` | saveGeometry, versionFocusQuery |
| `lib/queries/version-match.ts` | estimateCrop, matchPreviews |
| Δ `lib/queries/video-speech.query.ts` | fetchVideoCaptions, getSpeechQuery, speechKey |
| `lib/queries/view.query.ts` | getAssetsByOriginalPathQuery, getFolderTreeQuery, getUniqueOriginalPathsQuery |
| `lib/queries/workflow.query.ts` | createWorkflowMutation, deleteWorkflowMutation, getWorkflowForShareQuery, getWorkflowQuery, getWorkflowTriggersQuery, searchWorkflowsQuery, updateWorkflowMutation |

## 菜单、组件及其他直接数据入口

| 文件 | SDK 导入 | fetch 次数 |
| --- | --- | --- |
| `hooks.client.ts` | isHttpError | 0 |
| `lib/actions/context-menu-navigation.ts` | — | 0 |
| `lib/components/ActionMenuItem.svelte` | — | 0 |
| `lib/components/ApiKeyPermissionsPicker.svelte` | Permission | 0 |
| Δ `lib/components/DuplicateHints.svelte` | — | 0 |
| `lib/components/SchemaTagPicker.svelte` | getAllTags | 0 |
| Δ `lib/components/SmartVisibilityToggle.svelte` | — | 0 |
| Δ `lib/components/TagCatalog.svelte` | — | 0 |
| Δ `lib/components/TagDiscovery.svelte` | AssetMediaSize, getBaseUrl | 1 |
| Δ `lib/components/TagDuplicates.svelte` | — | 0 |
| Δ `lib/components/TagOrigin.svelte` | — | 0 |
| Δ `lib/components/TagRules.svelte` | AssetMediaSize | 0 |
| `lib/components/admin-settings/StorageTemplateSettings.svelte` | getStorageTemplateOptions | 0 |
| Δ `lib/components/album-page/AlbumBrowseToolbar.svelte` | AssetTypeEnum | 0 |
| Δ `lib/components/album-page/AlbumCard.svelte` | — | 0 |
| Δ `lib/components/album-page/AlbumCardGroup.svelte` | — | 0 |
| Δ `lib/components/album-page/AlbumCountBadge.svelte` | — | 0 |
| Δ `lib/components/album-page/AlbumExclusionStatus.svelte` | — | 0 |
| Δ `lib/components/album-page/AlbumShareBadge.svelte` | — | 0 |
| Δ `lib/components/album-page/AlbumsList.svelte` | — | 0 |
| Δ `lib/components/album-page/AlbumsTable.svelte` | — | 0 |
| Δ `lib/components/album-page/AlbumsTableRow.svelte` | AlbumUserRole | 0 |
| Δ `lib/components/album-page/album-browse.svelte.ts` | AssetOrder, AssetTypeEnum | 0 |
| `lib/components/asset-viewer/ActivityViewer.svelte` | ReactionType | 0 |
| Δ `lib/components/asset-viewer/AssetViewer.svelte` | AssetTypeEnum, AssetVisibility, getAssetInfo, getStack | 0 |
| Δ `lib/components/asset-viewer/AssetViewerNavBar.svelte` | AssetTypeEnum, AssetVisibility | 0 |
| Δ `lib/components/asset-viewer/CompositionReview.svelte` | AssetEditAction, AssetMediaSize, getFaces | 0 |
| Δ `lib/components/asset-viewer/DetailPanel.svelte` | AssetMediaSize, getAssetInfo | 0 |
| `lib/components/asset-viewer/DetailPanelDescription.svelte` | updateAsset | 0 |
| `lib/components/asset-viewer/DetailPanelLocation.svelte` | updateAsset | 0 |
| `lib/components/asset-viewer/DetailPanelStarRating.svelte` | updateAsset | 0 |
| `lib/components/asset-viewer/DetailPanelTags.svelte` | getAssetInfo | 0 |
| `lib/components/asset-viewer/FramingDialog.svelte` | AssetTypeEnum, AssetVisibility | 0 |
| `lib/components/asset-viewer/FramingPair.svelte` | AssetMediaSize | 0 |
| `lib/components/asset-viewer/ImagePanoramaViewer.svelte` | AssetMediaSize, viewAsset | 0 |
| `lib/components/asset-viewer/Insta360VideoViewer.svelte` | getBaseUrl | 2 |
| `lib/components/asset-viewer/PhotoReview.svelte` | AssetTypeEnum | 0 |
| `lib/components/asset-viewer/ReviewHistogram.svelte` | AssetMediaSize | 0 |
| `lib/components/asset-viewer/ReviewPreview.svelte` | AssetMediaSize | 0 |
| `lib/components/asset-viewer/SlideshowBar.svelte` | AssetTypeEnum | 0 |
| Δ `lib/components/asset-viewer/VersionPicker.svelte` | AssetMediaSize, AssetTypeEnum, deleteAssets | 0 |
| Δ `lib/components/asset-viewer/VideoNativeViewer.svelte` | AssetMediaSize, getAssetInfo | 1 |
| `lib/components/asset-viewer/actions/DeleteAction.svelte` | deleteAssets | 0 |
| `lib/components/asset-viewer/actions/RestoreAction.svelte` | restoreAssets | 0 |
| `lib/components/asset-viewer/actions/SetVisibilityAction.svelte` | AssetVisibility, updateAssets | 0 |
| Δ `lib/components/asset-viewer/editor/EditorPanel.svelte` | getAssetEdits | 0 |
| `lib/components/asset-viewer/editor/transform-tool/CropArea.svelte` | AssetMediaSize | 0 |
| Δ `lib/components/asset-viewer/nikon/NefStudio.svelte` | AssetMediaSize | 0 |
| Δ `lib/components/asset-viewer/nikon/access.ts` | AssetTypeEnum, AssetVisibility | 0 |
| Δ `lib/components/asset-viewer/nikon/catalog.ts` | — | 1 |
| Δ `lib/components/asset-viewer/nikon/decode.worker.ts` | — | 1 |
| Δ `lib/components/asset-viewer/nikon/studio.ts` | AssetMediaSize, getAssetInfo, getAssetMetadata, updateAssetMetadata | 1 |
| `lib/components/asset-viewer/photo-review.svelte.ts` | AssetTypeEnum | 0 |
| Δ `lib/components/asset-viewer/version-tree.ts` | AssetTypeEnum, deleteStacks, getAssetMetadata, getStack, removeAssetFromStack, updateBulkAssetMetadata, updateStack | 0 |
| `lib/components/asset-viewer/x5/X5InspViewer.svelte` | downloadAsset | 0 |
| `lib/components/asset-viewer/x5/x5-insp.ts` | AssetTypeEnum | 0 |
| `lib/components/asset-viewer/x5/x5-jpg.ts` | AssetTypeEnum | 0 |
| Δ `lib/components/assets/thumbnail/Thumbnail.svelte` | AssetMediaSize, AssetVisibility | 0 |
| `lib/components/assets/thumbnail/VideoThumbnail.svelte` | — | 1 |
| `lib/components/faces-page/AssignFaceSidePanel.svelte` | AssetTypeEnum | 0 |
| `lib/components/faces-page/PersonSidePanel.svelte` | AssetTypeEnum, createPerson | 0 |
| `lib/components/maintenance/MaintenanceBackupsList.svelte` | listDatabaseBackups | 0 |
| `lib/components/memories/MemoryCard.svelte` | MemoryType | 0 |
| `lib/components/pages/SharedLinkPage.svelte` | SharedLinkType, sharedLinkLogin | 0 |
| `lib/components/search/PendingRepair.svelte` | AssetMediaSize | 0 |
| `lib/components/search/PendingReview.svelte` | AssetMediaSize | 0 |
| `lib/components/search/PendingSuggestions.svelte` | AssetMediaSize | 0 |
| Δ `lib/components/search/SavedSearchCard.svelte` | AssetMediaSize | 0 |
| Δ `lib/components/search/SearchResults.svelte` | AssetVisibility, createAlbum, getPerson, getTagById, searchAssets, searchSmart | 0 |
| Δ `lib/components/search/SpeechHit.svelte` | — | 0 |
| `lib/components/share-page/IndividualSharedViewer.svelte` | getAssetInfo | 0 |
| Δ `lib/components/shared-components/Combobox.svelte` | — | 0 |
| `lib/components/shared-components/context-menu/ButtonContextMenu.svelte` | — | 0 |
| `lib/components/shared-components/context-menu/ContextMenu.svelte` | — | 0 |
| `lib/components/shared-components/context-menu/MenuOption.svelte` | — | 0 |
| Δ `lib/components/shared-components/gallery-viewer/GalleryViewer.svelte` | — | 0 |
| Δ `lib/components/shared-components/map/CityMapLayer.svelte` | — | 0 |
| `lib/components/shared-components/map/Map.svelte` | getMapMarkers | 0 |
| `lib/components/shared-components/map/PhotoMapPin.svelte` | AssetMediaSize | 0 |
| `lib/components/shared-components/map/geo-fill/GeoFill.svelte` | AssetMediaSize | 0 |
| `lib/components/shared-components/map/geo-fill/GeoFillMap.svelte` | AssetMediaSize | 0 |
| `lib/components/shared-components/map/geo-fill/GeoWriteReview.svelte` | AssetMediaSize | 0 |
| `lib/components/shared-components/navigation-bar/NotificationItem.svelte` | NotificationLevel, NotificationType | 0 |
| `lib/components/shared-components/navigation-bar/NotificationPanel.svelte` | NotificationType | 0 |
| `lib/components/shared-components/search-bar/SearchCameraSection.svelte` | SearchSuggestionType, getSearchSuggestions | 0 |
| `lib/components/shared-components/search-bar/SearchDeviceSection.svelte` | SearchSuggestionType, getSearchSuggestions | 0 |
| `lib/components/shared-components/search-bar/SearchLocationSection.svelte` | SearchSuggestionType, getSearchSuggestions | 0 |
| `lib/components/shared-components/search-bar/SearchTagsSection.svelte` | getAllTags | 0 |
| `lib/components/shared-components/side-bar/PurchaseInfo.svelte` | updateMyPreferences | 0 |
| Δ `lib/components/shared-components/side-bar/SavedSearchesSidebar.svelte` | — | 0 |
| `lib/components/shared-components/side-bar/SidebarGroupHeader.svelte` | — | 0 |
| Δ `lib/components/shared-components/side-bar/UserSidebar.svelte` | — | 0 |
| `lib/components/sidebar/Sidebar.svelte` | — | 0 |
| Δ `lib/components/timeline/MediaTimeline.svelte` | AssetOrder, AssetOrderBy, AssetTypeEnum, AssetVisibility | 0 |
| Δ `lib/components/timeline/PhotoOrder.svelte` | — | 0 |
| Δ `lib/components/timeline/Timeline.svelte` | — | 0 |
| Δ `lib/components/timeline/TimelineAssetContextMenu.svelte` | — | 0 |
| `lib/components/timeline/TimelineAssetViewer.svelte` | getAssetInfo | 0 |
| `lib/components/timeline/actions/ChangeDescriptionAction.svelte` | updateAssets | 0 |
| `lib/components/timeline/actions/ChangeLocationAction.svelte` | updateAssets | 0 |
| `lib/components/timeline/actions/DownloadAction.svelte` | getAssetInfo | 0 |
| `lib/components/timeline/actions/LinkLivePhotoAction.svelte` | getAssetInfo, updateAsset | 0 |
| `lib/components/timeline/actions/SetVisibilityAction.svelte` | AssetVisibility, updateAssets | 0 |
| `lib/components/user-settings-page/PinCodeCreateForm.svelte` | setupPinCode | 0 |
| `lib/components/user-settings-page/UserApiKeyGrid.svelte` | Permission | 0 |
| `lib/managers/AssetCacheManager.svelte.ts` | getAssetInfo, getAssetOcr, getFaces | 0 |
| `lib/managers/activity-manager.svelte.ts` | ReactionLevel, ReactionType, createActivity, deleteActivity, getActivities, getActivityStatistics | 0 |
| `lib/managers/asset-multi-select-manager.svelte.ts` | AssetVisibility | 0 |
| `lib/managers/asset-viewer-manager.svelte.ts` | getAssetInfo | 0 |
| `lib/managers/auth-manager.svelte.ts` | getMyPreferences, getMyUser, logout | 0 |
| `lib/managers/cast-manager.svelte.ts` | createSession | 0 |
| Δ `lib/managers/edit/edit-manager.svelte.ts` | editAsset, removeAssetEdits | 0 |
| `lib/managers/edit/transform-manager.svelte.ts` | AssetEditAction, AssetMediaSize, MirrorAxis | 0 |
| `lib/managers/feature-flags-manager.svelte.ts` | getServerFeatures | 0 |
| `lib/managers/localized-location-manager.svelte.ts` | getForkLocalizedNames | 0 |
| `lib/managers/memory-manager.svelte.ts` | MemorySearchOrder, MemoryType, deleteMemory, memoriesStatistics, removeMemoryAssets, searchMemories, updateMemory | 0 |
| `lib/managers/panorama-layout.svelte.ts` | AssetTypeEnum | 0 |
| `lib/managers/plugin-manager.svelte.ts` | WorkflowTrigger | 0 |
| `lib/managers/queue-manager.svelte.ts` | getQueues | 0 |
| `lib/managers/saved-search-sidebar-manager.svelte.ts` | — | 0 |
| Δ `lib/managers/search-manager.svelte.ts` | AssetTypeEnum, AssetVisibility, Orientation | 0 |
| `lib/managers/timeline-manager/group-insertion-cache.svelte.ts` | AssetOrder | 0 |
| `lib/managers/timeline-manager/internal/load-support.svelte.ts` | getTimeBucket | 0 |
| `lib/managers/timeline-manager/internal/search-support.svelte.ts` | AssetOrder, AssetOrderBy | 0 |
| `lib/managers/timeline-manager/timeline-day.svelte.ts` | AssetOrder, AssetOrderBy | 0 |
| `lib/managers/timeline-manager/timeline-exclusions.ts` | getBaseUrl | 1 |
| Δ `lib/managers/timeline-manager/timeline-manager.svelte.ts` | AssetOrder, AssetOrderBy, AssetTypeEnum, AssetVisibility, getAssetInfo, getTimeBuckets | 0 |
| `lib/managers/timeline-manager/timeline-month.svelte.ts` | AssetOrder, AssetOrderBy | 0 |
| `lib/managers/upload-manager.svelte.ts` | getSupportedMediaTypes | 0 |
| `lib/modals/AddUsersModal.svelte` | searchUsers | 0 |
| Δ `lib/modals/AlbumHeadingModal.svelte` | — | 0 |
| Δ `lib/modals/AlbumOptionsModal.svelte` | AlbumUserRole, AssetOrder, getBaseUrl | 1 |
| Δ `lib/modals/AlbumOrganizationModal.svelte` | — | 0 |
| `lib/modals/ApiKeyCreateModal.svelte` | Permission | 0 |
| `lib/modals/ApiKeyUpdateModal.svelte` | Permission | 0 |
| `lib/modals/AssetChangeDateModal.svelte` | updateAsset | 0 |
| `lib/modals/AssetSelectionChangeDateModal.svelte` | updateAssets | 0 |
| Δ `lib/modals/AssetTagModal.svelte` | getAllTags, upsertTags | 0 |
| `lib/modals/AvatarEditModal.svelte` | UserAvatarColor, deleteProfileImage, updateMyUser | 0 |
| `lib/modals/ClusterGroupUserSelectionModal.svelte` | searchUsers | 0 |
| `lib/modals/ClusterGroupUsersModal.svelte` | getClusterGroupUsers | 0 |
| `lib/modals/CreateFaceModal.svelte` | createPerson | 0 |
| `lib/modals/GeolocationPointPickerModal.svelte` | getForkSearchPlaces | 0 |
| `lib/modals/JobCreateModal.svelte` | ManualJobName | 0 |
| `lib/modals/ObtainiumConfigModal.svelte` | Permission | 0 |
| `lib/modals/PartnerSelectionModal.svelte` | PartnerDirection, getPartners, searchUsers | 0 |
| `lib/modals/PeopleFilterModal.svelte` | getClusterGroupUsers | 0 |
| `lib/modals/PersonEditAccessModal.svelte` | SharingDirection, getClusterGroupUsers, getUsersForPeople | 0 |
| Δ `lib/modals/PersonEditModal.svelte` | PersonUpdateStrategy | 0 |
| `lib/modals/PersonMergeSuggestionModal.svelte` | mergePeople | 0 |
| `lib/modals/PluginMethodPicker.svelte` | WorkflowTrigger | 0 |
| `lib/modals/ProfileImageCropperModal.svelte` | createProfileImage | 0 |
| Δ `lib/modals/SavedSearchEditor.svelte` | — | 0 |
| Δ `lib/modals/SearchPresetModal.svelte` | — | 0 |
| `lib/modals/SharedLinkCreateModal.svelte` | SharedLinkType | 0 |
| Δ `lib/modals/TagCreateModal.svelte` | — | 0 |
| `lib/modals/WorkflowAddStepModal.svelte` | WorkflowTrigger | 0 |
| `lib/modals/WorkflowDuplicateModal.svelte` | WorkflowTrigger | 0 |
| `lib/modals/WorkflowEditStepModal.svelte` | WorkflowTrigger | 0 |
| `lib/modals/WorkflowLogsModal.svelte` | WorkflowResult, getWorkflowLogs | 0 |
| `lib/modals/WorkflowTriggerPicker.svelte` | WorkflowTrigger | 0 |
| Δ `lib/queries/album-category.query.ts` | getBaseUrl | 2 |
| Δ `lib/queries/album-organization.query.ts` | getBaseUrl | 2 |
| Δ `lib/queries/album-sort.query.ts` | AssetTypeEnum, AssetVisibility, getBaseUrl, searchAssetStatistics, searchAssets | 1 |
| `lib/queries/album.query.ts` | AlbumUserRole, BulkIdErrorReason, addAssetsToAlbum, addAssetsToAlbums, addUsersToAlbum, createAlbum, deleteAlbum, getAlbumInfo, getAlbumMapMarkers, getAlbumStatistics, getAllAlbums, removeAssetFromAlbum, removeUserFromAlbum, updateAlbumInfo, updateAlbumUser | 0 |
| `lib/queries/api-key.query.ts` | createApiKey, deleteApiKey, getApiKeys, rotateApiKey, updateApiKey | 0 |
| Δ `lib/queries/asset.query.ts` | getAssetInfo, updateAsset, updateAssets | 0 |
| Δ `lib/queries/collection.query.ts` | AssetVisibility, getBaseUrl, searchAssets, searchSmart | 4 |
| `lib/queries/config-admin.query.ts` | getAdminConfig, getAdminConfigDefaults, updateAdminConfig | 0 |
| `lib/queries/config-public.query.ts` | getPublicConfig | 0 |
| `lib/queries/config-user.query.ts` | getUserConfig | 0 |
| `lib/queries/content-inventory.query.ts` | getBaseUrl | 1 |
| Δ `lib/queries/crop-version.query.ts` | getBaseUrl | 1 |
| `lib/queries/face.query.ts` | createFace, deleteFace, getFaces, reassignFacesById | 0 |
| `lib/queries/framing.query.ts` | AssetTypeEnum, AssetVisibility, getAssetInfo, getBaseUrl | 1 |
| `lib/queries/geo-fill.query.ts` | getBaseUrl | 1 |
| `lib/queries/library.query.ts` | createLibrary, deleteLibrary, getAllLibraries, getLibraryStatistics, scanLibrary, updateLibrary | 0 |
| `lib/queries/media-ai-review.query.ts` | getBaseUrl | 2 |
| `lib/queries/notification.query.ts` | getNotifications, updateNotification, updateNotifications | 0 |
| `lib/queries/offline-places.query.ts` | — | 1 |
| `lib/queries/passkey.query.ts` | deletePasskey, finishAuthentication, finishRegistration, searchPasskeys, startAuthentication, startRegistration, updatePasskey | 0 |
| `lib/queries/pending.query.ts` | getBaseUrl, searchAssetStatistics, searchAssets | 1 |
| `lib/queries/people-directory.ts` | getAllPeople, searchPerson | 0 |
| Δ `lib/queries/people-preferences.ts` | getAllPeople, getBaseUrl | 2 |
| `lib/queries/photo-versions.svelte.ts` | getBaseUrl | 1 |
| `lib/queries/photography-progress.query.ts` | getBaseUrl | 1 |
| `lib/queries/photography.query.ts` | getBaseUrl | 1 |
| `lib/queries/plugin.query.ts` | searchPluginMethods, searchPluginTemplates | 0 |
| `lib/queries/portrait.query.ts` | AssetTypeEnum, AssetVisibility, getAssetInfo, getBaseUrl | 2 |
| `lib/queries/queue.query.ts` | QueueCommand, QueueName, getQueue, runQueueCommandLegacy | 0 |
| `lib/queries/quick-search.ts` | SearchSuggestionType as Type, getSearchSuggestions | 0 |
| `lib/queries/scene-progress.query.ts` | getBaseUrl | 1 |
| `lib/queries/scene-stack.query.ts` | getBaseUrl | 1 |
| Δ `lib/queries/search-preset.query.ts` | AssetVisibility, deleteAlbum, getBaseUrl, searchAssets | 7 |
| `lib/queries/search.query.ts` | AssetTypeEnum, AssetVisibility, searchAssets, searchRandom | 0 |
| `lib/queries/server-info.query.ts` | getAboutInfo, getServerConfig, getServerStatistics, getStorage, getVersionHistory | 0 |
| `lib/queries/session.query.ts` | deleteAllSessions, deleteSession, getSessions | 0 |
| `lib/queries/shared-link.query.ts` | createSharedLink, getAllSharedLinks, removeSharedLink, removeSharedLinkAssets, updateSharedLink | 0 |
| Δ `lib/queries/smart-visibility.query.ts` | getBaseUrl | 2 |
| `lib/queries/studio.query.ts` | AssetTypeEnum, getTimeBucket, getTimeBuckets | 0 |
| Δ `lib/queries/tag-duplicates.query.ts` | getAllTags, searchAssetStatistics | 0 |
| Δ `lib/queries/tag-rules.query.ts` | getBaseUrl | 1 |
| Δ `lib/queries/tag-usage.query.ts` | getBaseUrl | 1 |
| Δ `lib/queries/unified-search.query.ts` | getBaseUrl | 4 |
| `lib/queries/user-admin.query.ts` | CalendarHeatmapType, createUserAdmin, deleteUserAdmin, getUserCalendarHeatmapAdmin, getUserPreferencesAdmin, getUserSessionsAdmin, getUserStatisticsAdmin, restoreUserAdmin, searchUsersAdmin, updateUserAdmin | 0 |
| `lib/queries/version-focus.query.ts` | getAssetEdits, getAssetInfo, getAssetMetadata, getStack, updateAssetMetadata | 0 |
| `lib/queries/version-match.ts` | AssetMediaSize | 1 |
| Δ `lib/queries/video-speech.query.ts` | getBaseUrl | 2 |
| `lib/queries/view.query.ts` | getAssetsByOriginalPath, getUniqueOriginalPaths | 0 |
| `lib/queries/workflow.query.ts` | createWorkflow, deleteWorkflow, getWorkflowForShare, getWorkflowTriggers, searchWorkflows, updateWorkflow | 0 |
| Δ `lib/route.ts` | IntegrityReport, QueueName, getBaseUrl | 0 |
| `lib/services/album.service.ts` | AlbumUserRole, addUsersToAlbum, deleteAlbum, getStack, updateAlbumInfo | 0 |
| Δ `lib/services/asset-context-menu.service.ts` | AssetTypeEnum, AssetVisibility | 0 |
| Δ `lib/services/asset.service.ts` | AssetJobName, AssetMediaSize, AssetTypeEnum, AssetVisibility, bulkTagAssets, getAssetInfo, runAssetJobs, updateAsset, updateAssets | 0 |
| `lib/services/database-backups.service.ts` | MaintenanceAction, deleteDatabaseBackup, getBaseUrl, listDatabaseBackups, setMaintenanceMode | 0 |
| `lib/services/integrity.service.ts` | IntegrityReport, ManualJobName, createJob, deleteIntegrityReport | 0 |
| `lib/services/iphone-backup.service.ts` | getBaseUrl | 1 |
| `lib/services/job.service.ts` | createJob | 0 |
| `lib/services/maintenance.service.ts` | MaintenanceAction, setMaintenanceMode | 0 |
| `lib/services/person-user.service.ts` | PeopleUsersUpsertType, PersonUserRole, removeUsersFromPeople, upsertPeopleUsers | 0 |
| Δ `lib/services/person.service.ts` | PersonUpdateStrategy, getPerson, updatePerson | 0 |
| `lib/services/photo-copilot.service.ts` | getBaseUrl | 1 |
| `lib/services/photo-edit-advice.service.ts` | getBaseUrl | 1 |
| `lib/services/pipeline-pause.service.ts` | getBaseUrl | 1 |
| `lib/services/queue.service.ts` | QueueCommand, QueueName, emptyQueue, getQueue, runQueueCommandLegacy, updateQueue | 0 |
| `lib/services/stack.service.ts` | createStack, deleteAssets, deleteStacks, getStack, removeAssetFromStack, updateStack | 0 |
| `lib/services/tag.service.ts` | deleteTag, updateTag, upsertTags | 0 |
| `lib/services/timeline-date.service.ts` | getBaseUrl | 1 |
| `lib/services/trash.service.ts` | emptyTrash, restoreTrash | 0 |
| `lib/services/user-admin.service.ts` | UserStatus | 0 |
| `lib/services/user.service.ts` | changePassword, lockAuthSession, resetPinCode | 0 |
| `lib/services/workflow.service.ts` | WorkflowTrigger | 0 |
| `lib/stores/context-menu.store.ts` | — | 0 |
| `lib/stores/sidebar.svelte.ts` | — | 0 |
| `lib/stores/websocket.ts` | MaintenanceAction | 0 |
| `lib/utils.ts` | AssetMediaSize, AssetTypeEnum, MemoryType, finishOAuth, getAssetOriginalPath, getAssetPlaybackPath, getAssetThumbnailPath, getBaseUrl, getPeopleThumbnailPath, getUserProfileImagePath, linkOAuthAccount, startOAuth, unlinkOAuthAccount | 0 |
| `lib/utils/actions.ts` | AssetVisibility, deleteAssets as deleteBulk, restoreAssets | 0 |
| Δ `lib/utils/asset-pipeline.ts` | QueueName | 0 |
| `lib/utils/asset-utils.ts` | AssetVisibility, getBaseUrl, getDownloadInfo, untagAssets, updateAsset, updateAssets | 0 |
| Δ `lib/utils/browse-snapshot.ts` | getBaseUrl | 3 |
| `lib/utils/cast/gcast-destination.svelte.ts` | — | 1 |
| `lib/utils/client.ts` | setFetch | 0 |
| `lib/utils/content-preflight.ts` | AssetMediaStatus, getBaseUrl | 1 |
| `lib/utils/context-menu.ts` | — | 0 |
| `lib/utils/file-uploader.ts` | AssetMediaStatus, AssetUploadAction, AssetVisibility, checkBulkUpload, getBaseUrl | 0 |
| `lib/utils/handle-error.ts` | isHttpError | 0 |
| `lib/utils/license-utils.ts` | setServerLicense, setUserLicense | 1 |
| `lib/utils/maintenance.ts` | MaintenanceAction, getMaintenanceStatus, maintenanceLogin | 0 |
| Δ `lib/utils/media-categories.ts` | AssetTypeEnum, MediaResolution | 0 |
| `lib/utils/people-utils.ts` | AssetTypeEnum | 0 |
| `lib/utils/photo-order.svelte.ts` | AssetOrder | 0 |
| `lib/utils/pipeline-layout.ts` | QueueName | 0 |
| Δ `lib/utils/pipeline-runtime.ts` | QueueName | 0 |
| `lib/utils/purchase-utils.ts` | updateMyPreferences | 0 |
| `lib/utils/shared-links.ts` | getMySharedLink, isHttpError | 0 |
| `lib/utils/timeline-util.ts` | AssetOrderBy, AssetTypeEnum | 0 |
| `lib/utils/workflow.ts` | WorkflowTrigger | 0 |
| `lib/workers/city-map.ts` | — | 1 |
| Δ `routes/(user)/+layout.svelte` | — | 0 |
| Δ `routes/(user)/albums/[[photos=photos]]/[[assetId=id]]/+page.svelte` | AssetTypeEnum | 0 |
| Δ `routes/(user)/albums/[albumId=id]/[[photos=photos]]/[[assetId=id]]/+page.svelte` | AlbumUserRole, AssetVisibility | 0 |
| Δ `routes/(user)/albums/[albumId=id]/[[photos=photos]]/[[assetId=id]]/AlbumTags.svelte` | getAllTags, updateAlbumInfo, upsertTags | 0 |
| Δ `routes/(user)/albums/[albumId=id]/[[photos=photos]]/[[assetId=id]]/AlbumTitle.svelte` | — | 0 |
| `routes/(user)/archive/[[photos=photos]]/[[assetId=id]]/+page.svelte` | AssetVisibility | 0 |
| Δ `routes/(user)/explore/[[photos=photos]]/[[assetId=id]]/ExploreHome.svelte` | AssetMediaSize | 0 |
| `routes/(user)/explore/[[photos=photos]]/[[assetId=id]]/ExploreStories.svelte` | AssetMediaSize, getBaseUrl | 1 |
| `routes/(user)/locked/[[photos=photos]]/[[assetId=id]]/+page.svelte` | AssetVisibility | 0 |
| `routes/(user)/locked/[[photos=photos]]/[[assetId=id]]/+page.ts` | getAuthStatus | 0 |
| `routes/(user)/map/[[photos=photos]]/[[assetId=id]]/MapTimelinePanel.svelte` | AssetVisibility | 0 |
| `routes/(user)/memories/[id]/[[photos=photos]]/[[assetId=id]]/MemoryPhotoViewer.svelte` | AssetMediaSize | 0 |
| `routes/(user)/memories/[id]/[[photos=photos]]/[[assetId=id]]/MemoryVideoViewer.svelte` | AssetMediaSize | 0 |
| `routes/(user)/memories/[id]/[[photos=photos]]/[[assetId=id]]/MemoryViewer.svelte` | AssetMediaSize, AssetTypeEnum, MemoryType, getAssetInfo | 0 |
| `routes/(user)/partners/[userId]/[[photos=photos]]/[[assetId=id]]/+page.svelte` | AssetVisibility | 0 |
| `routes/(user)/partners/[userId]/[[photos=photos]]/[[assetId=id]]/+page.ts` | getUser | 0 |
| Δ `routes/(user)/pending/[[photos=photos]]/[[assetId=id]]/+page.svelte` | — | 0 |
| Δ `routes/(user)/people/+page.svelte` | getClusterGroupUsers, getPerson | 0 |
| Δ `routes/(user)/people/[personId]/[[photos=photos]]/[[assetId=id]]/+page.svelte` | AssetTypeEnum, AssetVisibility, updatePerson | 0 |
| `routes/(user)/people/[personId]/[[photos=photos]]/[[assetId=id]]/+page.ts` | getPerson, getPersonStatistics | 0 |
| `routes/(user)/people/[personId]/[[photos=photos]]/[[assetId=id]]/MergeFaceSelector.svelte` | getPerson, mergePeople | 0 |
| `routes/(user)/people/[personId]/[[photos=photos]]/[[assetId=id]]/UnmergeFaceSelector.svelte` | createPerson, reassignFaces | 0 |
| Δ `routes/(user)/people/graph/+page.svelte` | — | 0 |
| Δ `routes/(user)/people/graph/Evidence.svelte` | AssetMediaSize, AssetTypeEnum, getBaseUrl, searchAssets | 1 |
| `routes/(user)/people/graph/GraphPhoto.svelte` | AssetMediaSize, getFaces | 0 |
| Δ `routes/(user)/people/graph/PersonName.svelte` | — | 0 |
| `routes/(user)/people/graph/graph.ts` | getBaseUrl | 1 |
| `routes/(user)/people/manage/+page.svelte` | updatePeople | 0 |
| `routes/(user)/people/person-menu.ts` | — | 0 |
| `routes/(user)/photo-edit-advice/+page.svelte` | AssetMediaSize | 0 |
| `routes/(user)/photography/EvidencePhoto.svelte` | AssetMediaSize | 0 |
| `routes/(user)/photography/ExampleStage.svelte` | AssetMediaSize, getAssetInfo | 0 |
| `routes/(user)/photography/PhotographyResearch.svelte` | AssetMediaSize, getAssetInfo | 0 |
| `routes/(user)/photography/PortraitBoard.svelte` | AssetMediaSize | 0 |
| `routes/(user)/photography/ThemeSummary.svelte` | getAssetInfo | 0 |
| `routes/(user)/photos/[[assetId=id]]/+page.svelte` | AssetTypeEnum | 0 |
| `routes/(user)/places/+page.ts` | getAssetsByCity | 0 |
| `routes/(user)/places/PlacesCardGroup.svelte` | AssetMediaSize | 0 |
| `routes/(user)/random/[[photos=photos]]/[[assetId=id]]/+page.svelte` | AssetTypeEnum | 0 |
| `routes/(user)/recently-added/[[photos=photos]]/[[assetId=id]]/+page.svelte` | AssetOrderBy, AssetVisibility | 0 |
| Δ `routes/(user)/saved-searches/[[photos=photos]]/[[assetId=id]]/+page.svelte` | getBaseUrl | 1 |
| `routes/(user)/search/[[photos=photos]]/[[assetId=id]]/FramingGallery.svelte` | AssetMediaSize, AssetTypeEnum, AssetVisibility, getAssetInfo | 0 |
| `routes/(user)/search/[[photos=photos]]/[[assetId=id]]/PortraitGallery.svelte` | AssetMediaSize | 0 |
| `routes/(user)/search/[[photos=photos]]/[[assetId=id]]/PortraitTile.svelte` | AssetMediaSize | 0 |
| `routes/(user)/search/[[photos=photos]]/[[assetId=id]]/ReviewGallery.svelte` | AssetMediaSize | 0 |
| `routes/(user)/shared-links/(list)/+layout.svelte` | SharedLinkType | 0 |
| `routes/(user)/shared-links/(list)/SharedLinkCard.svelte` | SharedLinkType | 0 |
| `routes/(user)/shared-links/(list)/[id]/edit/+page.svelte` | SharedLinkType | 0 |
| `routes/(user)/sharing/+page.ts` | PartnerDirection, getPartners | 0 |
| `routes/(user)/studio/Session.svelte` | AssetMediaSize | 0 |
| Δ `routes/(user)/tags/[[photos=photos]]/[[assetId=id]]/+page.svelte` | getAllTags | 0 |
| `routes/(user)/tags/[[photos=photos]]/[[assetId=id]]/+page.ts` | getAllTags | 0 |
| `routes/(user)/trash/[[photos=photos]]/[[assetId=id]]/RestoreAction.svelte` | restoreAssets | 0 |
| `routes/(user)/user-settings/DownloadSettings.svelte` | updateMyPreferences | 0 |
| `routes/(user)/user-settings/FeatureSettings.svelte` | AssetOrder, PersonUpdateStrategy, updateMyPreferences | 0 |
| `routes/(user)/user-settings/NotificationsSettings.svelte` | updateMyPreferences | 0 |
| `routes/(user)/user-settings/PinCodeChangeForm.svelte` | changePinCode | 0 |
| `routes/(user)/user-settings/PinCodeSettings.svelte` | getAuthStatus | 0 |
| `routes/(user)/user-settings/SharingSettings.svelte` | PartnerDirection, acceptClusterGroupRequest, clusterGroupRegeneratePeople, createClusterGroupRequest, createPartner, deleteClusterGroupRequest, getClusterGroupRequests, getClusterGroupRequestsForGroup, getClusterGroupUsers, getMyUser, getPartners, leaveClusterGroup, removePartner, searchUsers, updatePartner | 0 |
| `routes/(user)/user-settings/UserProfileSettings.svelte` | updateMyUser | 0 |
| `routes/(user)/user-settings/UserPurchaseSettings.svelte` | deleteUserLicense as deleteIndividualProductKey, deleteServerLicense as deleteServerProductKey, getMyUser, getServerLicense, isHttpError | 0 |
| `routes/(user)/user-settings/UserUsageStatistic.svelte` | AssetVisibility, CalendarHeatmapType, getAssetStatistics, getMyCalendarHeatmap | 0 |
| Δ `routes/(user)/utilities/UtilitiesMenu.svelte` | — | 0 |
| `routes/(user)/utilities/duplicates/[[photos=photos]]/[[assetId=id]]/+page.svelte` | createStack, deleteDuplicates, resolveDuplicates, updateAssets | 0 |
| `routes/(user)/utilities/duplicates/[[photos=photos]]/[[assetId=id]]/+page.ts` | getAssetDuplicates | 0 |
| `routes/(user)/utilities/duplicates/[[photos=photos]]/[[assetId=id]]/DuplicatesCompareControl.svelte` | getAssetInfo | 0 |
| `routes/(user)/utilities/geolocation/+page.svelte` | AssetVisibility, getAssetInfo, updateAssets | 0 |
| `routes/(user)/utilities/large-files/[[photos=photos]]/[[assetId=id]]/+page.ts` | searchLargeAssets | 0 |
| `routes/(user)/utilities/media-ai-review/MediaAiCatalog.svelte` | AssetMediaSize | 0 |
| `routes/(user)/videos/[[photos=photos]]/[[assetId=id]]/+page.svelte` | AssetTypeEnum | 0 |
| `routes/(user)/workflows/[workflowId]/WorkflowJsonEditor.svelte` | WorkflowTrigger | 0 |
| `routes/(user)/workflows/[workflowId]/WorkflowStepCard.svelte` | getTagById | 0 |
| `routes/+layout.svelte` | getServerConfig | 0 |
| `routes/+page.svelte` | startDatabaseRestoreFlow | 0 |
| `routes/VersionAnnouncement.svelte` | ReleaseType | 0 |
| `routes/admin/backups/+page.ts` | getConfig, updateConfig | 0 |
| `routes/admin/maintenance/+page.svelte` | IntegrityReport, ManualJobName, getIntegrityReportSummary, getQueuesLegacy | 0 |
| `routes/admin/maintenance/+page.ts` | getIntegrityReportSummary, getServerVersion, listDatabaseBackups | 0 |
| `routes/admin/maintenance/integrity-report/[type]/+page.svelte` | IntegrityReport, getIntegrityReport, getQueuesLegacy | 0 |
| `routes/admin/maintenance/integrity-report/[type]/+page.ts` | IntegrityReport, getIntegrityReport | 0 |
| `routes/admin/queues/+page.svelte` | QueueName | 0 |
| `routes/admin/queues/ActiveFiles.svelte` | getBaseUrl | 1 |
| `routes/admin/queues/PhotoPairs.svelte` | getBaseUrl | 2 |
| `routes/admin/queues/PipelineCanvas.svelte` | QueueName | 0 |
| `routes/admin/queues/PipelinePausePanel.svelte` | QueueName | 0 |
| `routes/admin/queues/QueueCard.svelte` | QueueCommand, QueueName | 0 |
| `routes/admin/queues/QueueConcurrency.svelte` | QueueName | 0 |
| Δ `routes/admin/queues/QueueGraph.svelte` | AssetJobName, QueueName, getAssetInfo, getBaseUrl, runAssetJobs | 1 |
| `routes/admin/queues/QueuePanel.svelte` | QueueCommand, QueueName, runQueueCommandLegacy | 0 |
| `routes/admin/queues/ThumbnailIssues.svelte` | getBaseUrl | 2 |
| `routes/admin/queues/[name]/+page.ts` | QueueJobStatus, getQueue, getQueueJobs | 0 |
| `routes/admin/system-settings/AuthSettings.svelte` | OAuthTokenEndpointAuthMethod, unlinkAllOAuthAccountsAdmin | 0 |
| `routes/admin/system-settings/FFmpegSettings.svelte` | AudioCodec, CQMode, HlsVideoResolution, ToneMapping, TranscodeHWAccel, TranscodePolicy, VideoCodec, VideoContainer | 0 |
| `routes/admin/system-settings/ImageSettings.svelte` | Colorspace, ImageFormat | 0 |
| `routes/admin/system-settings/JobSettings.svelte` | QueueName | 0 |
| `routes/admin/system-settings/LoggingSettings.svelte` | LogLevel | 0 |
| `routes/admin/system-settings/NewVersionCheckSettings.svelte` | ReleaseChannel | 0 |
| `routes/admin/system-settings/NotificationSettings.svelte` | sendTestEmailAdmin | 0 |
| `routes/admin/system-settings/TemplateSettings.svelte` | getNotificationTemplateAdmin | 0 |
| `routes/auth/login/+page.svelte` | login | 0 |
| `routes/auth/onboarding/+page.svelte` | setUserOnboarding, updateAdminOnboarding | 0 |
| `routes/auth/onboarding/OnboardingUserPrivacy.svelte` | updateMyPreferences | 0 |
| `routes/auth/pin-prompt/+page.svelte` | unlockAuthSession | 0 |
| `routes/auth/pin-prompt/+page.ts` | getAuthStatus | 0 |
| `routes/auth/register/+page.svelte` | signUpAdmin | 0 |
| `routes/maintenance/+page.svelte` | MaintenanceAction | 0 |
| `routes/maintenance/+page.ts` | getServerVersion | 0 |
| `routes/maintenance/RestoreFlowDetectInstall.svelte` | detectPriorInstall | 0 |
| `service-worker/request.ts` | — | 1 |
