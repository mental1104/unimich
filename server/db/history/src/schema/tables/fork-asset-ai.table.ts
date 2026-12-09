import {
  Check,
  Column,
  CreateDateColumn,
  ForeignKeyColumn,
  Index,
  PrimaryColumn,
  Table,
  UpdateDateColumn,
  type Generated,
  type Timestamp,
} from '@immich/sql-tools';
import type {
  AnalysisManifest,
  AnalysisProfile,
  GroupInputEvidence,
  GroupKind,
  GroupReview,
  PhotoReview,
  VideoReview,
} from 'src/media-ai/contract.js';
import { AssetTable } from 'src/schema/tables/asset.table.js';
import { UserTable } from 'src/schema/tables/user.table.js';

/** 独立图库快照的全量分页位置，资产任务与有限重试仍由任务状态表持久化。 */
@Table('fork_asset_ai_scan')
export class ForkAssetAiScanTable {
  @ForeignKeyColumn(() => UserTable, { primary: true, onDelete: 'CASCADE', onUpdate: 'CASCADE', index: false })
  ownerId!: string;

  @PrimaryColumn({ type: 'text' })
  taskName!: string;

  @Column({ type: 'text' })
  revision!: string;

  /** 游标记录键值，旧页资产被删除时仍可定位下一页。 */
  @Column({ type: 'uuid' })
  afterId!: string;
}

/** 只保存一次模型提交的计量和终态。没有终态的行表示调用结果未确认。 */
@Table('fork_asset_ai_model_call')
@Index({ columns: ['ownerId', 'profile'] })
@Check({ name: 'fork_asset_ai_model_call_profile_check', expression: `"profile" IN ('photo', 'video', 'group')` })
@Check({ name: 'fork_asset_ai_model_call_terminal_chk', expression: `("finishedAt" IS NULL) = ("outcome" IS NULL)` })
@Check({
  name: 'fork_asset_ai_model_call_attempt_chk',
  expression: `("assetId" IS NULL AND "taskGeneration" IS NULL AND "taskAttempt" IS NULL)
    OR ("taskGeneration" IS NOT NULL AND "taskGeneration" > 0 AND "taskAttempt" IS NOT NULL AND "taskAttempt" > 0)`,
})
export class ForkAssetAiModelCallTable {
  @PrimaryColumn({ type: 'uuid' })
  id!: string;

  @ForeignKeyColumn(() => UserTable, { onDelete: 'CASCADE', onUpdate: 'CASCADE', index: false })
  ownerId!: string;

  /** 单件资产或分组种子被删除时解除引用，保留用于总量统计的调用和终态。 */
  @ForeignKeyColumn(() => AssetTable, { nullable: true, onUpdate: 'CASCADE', onDelete: 'SET NULL' })
  assetId!: string | null;

  /** 当前有效租约的代次与尝试次数；旧版计量没有关联，保持为空。 */
  @Column({ type: 'integer', nullable: true })
  taskGeneration!: number | null;

  @Column({ type: 'integer', nullable: true })
  taskAttempt!: number | null;

  @Column({ type: 'text' })
  profile!: AnalysisProfile | 'group';

  @Column({ type: 'text' })
  provider!: string;

  @Column({ type: 'text' })
  modelId!: string;

  @Column({ type: 'timestamp with time zone', default: () => 'now()' })
  startedAt!: Generated<Timestamp>;

  @Column({ type: 'timestamp with time zone', nullable: true })
  finishedAt!: Timestamp | null;

  @Column({ type: 'text', nullable: true })
  outcome!: string | null;

  @Column({ type: 'integer', nullable: true })
  inputTokens!: number | null;

  @Column({ type: 'integer', nullable: true })
  outputTokens!: number | null;
}

/** 每个资产和 Profile 保留最后一份完整、校验通过的结果。 */
@Table('fork_asset_ai_analysis')
@Index({ columns: ['analysisProfile', 'sceneType'] })
@Index({ columns: ['analysisProfile', 'keeperScore'] })
@Index({ columns: ['inputFingerprint'] })
@Index({ columns: ['tags'], using: 'gin' })
@Index({
  name: 'fork_asset_ai_analysis_photo_genres_idx',
  using: 'gin',
  expression: `(result -> 'genres')`,
  where: `"analysisProfile" = 'photo'`,
})
@Index({
  name: 'fork_asset_ai_analysis_low_focus_idx',
  expression: `"keeperScore" DESC NULLS LAST, "assetId"`,
  where: `"analysisProfile" = 'photo' AND result #>> '{focus,score}' IN ('1', '2')`,
  // 同步工具读取索引时不保留列排序及空值方向，因此由迁移管理。
  synchronize: false,
})
@Check({ name: 'fork_asset_ai_analysis_profile_chk', expression: `"analysisProfile" IN ('photo', 'video')` })
@Check({
  name: 'fork_asset_ai_analysis_scores_chk',
  expression: `"technicalScore" BETWEEN 1 AND 5 AND "aestheticScore" BETWEEN 1 AND 5 AND "keeperScore" BETWEEN 1 AND 5 AND "confidence" BETWEEN 0 AND 1`,
})
export class ForkAssetAiAnalysisTable {
  @ForeignKeyColumn(() => AssetTable, { primary: true, onDelete: 'CASCADE', onUpdate: 'CASCADE', index: false })
  assetId!: string;

  @PrimaryColumn({ type: 'text' })
  analysisProfile!: AnalysisProfile;

  @Column({ type: 'text' })
  sourceChecksum!: string;

  /** 数据库媒体代次加已选 Profile/模型，供扫描时廉价比较。 */
  @Column({ type: 'text' })
  sourceRevision!: string;

  /** 实际模型输入指纹，包含预览/片段清单与规范版本。 */
  @Column({ type: 'text' })
  inputFingerprint!: string;

  @Column({ type: 'integer' })
  schemaVersion!: number;

  @Column({ type: 'text' })
  pipelineVersion!: string;

  @Column({ type: 'text' })
  provider!: string;

  @Column({ type: 'text' })
  modelId!: string;

  @Column({ type: 'text' })
  promptVersion!: string;

  @Column({ type: 'jsonb' })
  inputManifest!: AnalysisManifest;

  @Column({ type: 'text' })
  summary!: string;

  @Column({ type: 'text' })
  sceneType!: string;

  @Column({ type: 'text', array: true })
  tags!: string[];

  @Column({ type: 'smallint', nullable: true })
  technicalScore!: number | null;

  @Column({ type: 'smallint', nullable: true })
  aestheticScore!: number | null;

  @Column({ type: 'smallint', nullable: true })
  keeperScore!: number | null;

  @Column({ type: 'text' })
  recommendation!: PhotoReview['recommendation'];

  @Column({ type: 'real' })
  confidence!: number;

  @Column({ type: 'jsonb' })
  result!: PhotoReview | VideoReview;

  @Column({ type: 'integer' })
  elapsedMs!: number;

  @Column({ type: 'integer', nullable: true })
  inputTokens!: number | null;

  @Column({ type: 'integer', nullable: true })
  outputTokens!: number | null;

  @Column({ type: 'timestamp with time zone' })
  analyzedAt!: Timestamp;

  @CreateDateColumn()
  createdAt!: Generated<Timestamp>;

  @UpdateDateColumn()
  updatedAt!: Generated<Timestamp>;
}

/** 一个所有者内的候选关系及最近一次确认结果。 */
@Table('fork_asset_ai_group')
@Index({ columns: ['ownerId', 'kind'] })
@Check({
  name: 'fork_asset_ai_group_kind_chk',
  expression: `"kind" IN ('exact_duplicate', 'visual_duplicate', 'burst_sequence', 'same_scene', 'same_subject')`,
})
@Check({ name: 'fork_asset_ai_group_confidence_chk', expression: `"confidence" BETWEEN 0 AND 1` })
export class ForkAssetAiGroupTable {
  @PrimaryColumn({ type: 'uuid' })
  id!: string;

  @ForeignKeyColumn(() => UserTable, { onDelete: 'CASCADE', onUpdate: 'CASCADE', index: false })
  ownerId!: string;

  @Column({ type: 'text' })
  kind!: GroupKind;

  @Column({ type: 'real' })
  confidence!: number;

  @Column({ type: 'text' })
  algorithmVersion!: string;

  @Column({ type: 'text' })
  inputFingerprint!: string;

  @Column({ type: 'jsonb' })
  basis!: {
    sources: string[];
    reason: string;
    memberCount: number;
    provider?: string;
    modelId?: string;
    inputEvidence?: GroupInputEvidence;
  };

  @ForeignKeyColumn(() => AssetTable, { onDelete: 'SET NULL', onUpdate: 'CASCADE', nullable: true })
  representativeAssetId!: string | null;

  @Column({ type: 'boolean' })
  accepted!: boolean;

  @CreateDateColumn()
  createdAt!: Generated<Timestamp>;

  @UpdateDateColumn()
  updatedAt!: Generated<Timestamp>;
}

/** 分组消失或成员变动时可以保留已有人工决定，AI 更新只操作模型字段。 */
@Table('fork_asset_ai_group_member')
@Index({ columns: ['assetId'] })
export class ForkAssetAiGroupMemberTable {
  @ForeignKeyColumn(() => ForkAssetAiGroupTable, {
    primary: true,
    onDelete: 'CASCADE',
    onUpdate: 'CASCADE',
    index: false,
  })
  groupId!: string;

  @ForeignKeyColumn(() => AssetTable, { primary: true, onDelete: 'CASCADE', onUpdate: 'CASCADE', index: false })
  assetId!: string;

  @Column({ type: 'integer', nullable: true })
  rank!: number | null;

  @Column({ type: 'text' })
  role!: 'representative' | 'member';

  @Column({ type: 'text', nullable: true })
  aiRecommendation!: GroupReview['members'][number]['recommendation'] | null;

  @Column({ type: 'text', nullable: true })
  selectionReason!: string | null;

  @Column({ type: 'jsonb', nullable: true })
  comparisonResult!: { evidence: string[] } | null;

  @Column({ type: 'text', nullable: true })
  userDecision!: Generated<string | null>;

  @Column({ type: 'timestamp with time zone', nullable: true })
  reviewedAt!: Generated<Timestamp | null>;

  @Column({ type: 'boolean' })
  active!: boolean;
}
