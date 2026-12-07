import { ActivityController } from 'src/controllers/activity.controller.js';
import { AlbumCategoryController } from 'src/controllers/album-category.controller.js';
import { AlbumController } from 'src/controllers/album.controller.js';
import { ApiKeyController } from 'src/controllers/api-key.controller.js';
import { AppController } from 'src/controllers/app.controller.js';
import { AssetFilesController } from 'src/controllers/asset-file.controller.js';
import { AssetMediaController } from 'src/controllers/asset-media.controller.js';
import { AssetController } from 'src/controllers/asset.controller.js';
import { AuthAdminController } from 'src/controllers/auth-admin.controller.js';
import { AuthController } from 'src/controllers/auth.controller.js';
import { ClusterGroupController } from 'src/controllers/cluster-group.controller.js';
import { ConfigAdminController } from 'src/controllers/config-admin.controller.js';
import { ConfigPublicController } from 'src/controllers/config-public.controller.js';
import { ConfigUserController } from 'src/controllers/config-user.controller.js';
import { DatabaseBackupController } from 'src/controllers/database-backup.controller.js';
import { DownloadController } from 'src/controllers/download.controller.js';
import { DuplicateController } from 'src/controllers/duplicate.controller.js';
import { FaceController } from 'src/controllers/face.controller.js';
import { ForkSearchController } from 'src/controllers/fork-search.controller.js';
import { ForkVideoPlaybackController } from 'src/controllers/fork-video-playback.controller.js';
import { Insta360PreviewController } from 'src/controllers/insta360-preview.controller.js';
import { IntegrityAdminController } from 'src/controllers/integrity-admin.controller.js';
import { IphoneBackupController } from 'src/controllers/iphone-backup.controller.js';
import { JobController } from 'src/controllers/job.controller.js';
import { LibraryController } from 'src/controllers/library.controller.js';
import { MaintenanceController } from 'src/controllers/maintenance.controller.js';
import { MapController } from 'src/controllers/map.controller.js';
import { MediaAiReviewController } from 'src/controllers/media-ai-review.controller.js';
import { MemoryController } from 'src/controllers/memory.controller.js';
import { NotificationAdminController } from 'src/controllers/notification-admin.controller.js';
import { NotificationController } from 'src/controllers/notification.controller.js';
import { OAuthController } from 'src/controllers/oauth.controller.js';
import { PartnerController } from 'src/controllers/partner.controller.js';
import { PasskeyController } from 'src/controllers/passkey.controller.js';
import { PersonController } from 'src/controllers/person.controller.js';
import { PhotoCopilotController } from 'src/controllers/photo-copilot.controller.js';
import { PhotoEditAdviceController } from 'src/controllers/photo-edit-advice.controller.js';
import { PipelineController } from 'src/controllers/pipeline.controller.js';
import { PluginController } from 'src/controllers/plugin.controller.js';
import { QueueController } from 'src/controllers/queue.controller.js';
import { SceneStackController } from 'src/controllers/scene-stack.controller.js';
import { SearchPresetController } from 'src/controllers/search-preset.controller.js';
import { SearchController } from 'src/controllers/search.controller.js';
import { ServerController } from 'src/controllers/server.controller.js';
import { SessionController } from 'src/controllers/session.controller.js';
import { SharedLinkController } from 'src/controllers/shared-link.controller.js';
import { StackController } from 'src/controllers/stack.controller.js';
import { SyncController } from 'src/controllers/sync.controller.js';
import { SystemConfigController } from 'src/controllers/system-config.controller.js';
import { SystemMetadataController } from 'src/controllers/system-metadata.controller.js';
import { TagController } from 'src/controllers/tag.controller.js';
import { TimelineDateController } from 'src/controllers/timeline-date.controller.js';
import { TimelineController } from 'src/controllers/timeline.controller.js';
import { TrashController } from 'src/controllers/trash.controller.js';
import { UserAdminController } from 'src/controllers/user-admin.controller.js';
import { UserController } from 'src/controllers/user.controller.js';
import { VideoStreamController } from 'src/controllers/video-stream.controller.js';
import { ViewController } from 'src/controllers/view.controller.js';
import { WorkflowController } from 'src/controllers/workflow.controller.js';

export const controllers = [
  Insta360PreviewController,
  ForkVideoPlaybackController,
  ApiKeyController,
  AlbumCategoryController,
  ActivityController,
  AlbumController,
  AppController,
  AssetController,
  AssetFilesController,
  AssetMediaController,
  AuthController,
  AuthAdminController,
  ClusterGroupController,
  ConfigUserController,
  ConfigAdminController,
  ConfigPublicController,
  DatabaseBackupController,
  DownloadController,
  DuplicateController,
  FaceController,
  IntegrityAdminController,
  IphoneBackupController,
  JobController,
  LibraryController,
  MaintenanceController,
  MapController,
  MediaAiReviewController,
  MemoryController,
  NotificationController,
  NotificationAdminController,
  OAuthController,
  PartnerController,
  PasskeyController,
  PersonController,
  PhotoCopilotController,
  SceneStackController,
  PhotoEditAdviceController,
  PluginController,
  QueueController,
  PipelineController,
  TimelineDateController,
  SearchController,
  SearchPresetController,
  ForkSearchController,
  ServerController,
  SessionController,
  SharedLinkController,
  StackController,
  SyncController,
  SystemConfigController,
  SystemMetadataController,
  TagController,
  TimelineController,
  TrashController,
  UserAdminController,
  UserController,
  VideoStreamController,
  ViewController,
  WorkflowController,
];
