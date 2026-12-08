import {
  Check,
  Column,
  CreateDateColumn,
  ForeignKeyColumn,
  Index,
  PrimaryColumn,
  Table,
  Timestamp,
  Unique,
  type Generated,
} from '@immich/sql-tools';
import { AssetTable } from 'src/schema/tables/asset.table.js';

/** 全局不可变内容目录；不关联用户，所有访问必须经过用户资产的版本引用。 */
@Table('fork_content_object')
@Unique({ name: 'fork_content_object_path_key', columns: ['path'] })
@Unique({
  name: 'fork_content_object_fingerprintVersion_kind_fingerprint_key',
  columns: ['fingerprintVersion', 'kind', 'fingerprint'],
})
@Check({ name: 'fork_content_object_fingerprintVersion_check', expression: '"fingerprintVersion" > 0' })
@Check({ name: 'fork_content_object_kind_check', expression: "kind IN ('whole-file', 'image-body')" })
@Check({ name: 'fork_content_object_fileSHA256_check', expression: 'octet_length("fileSHA256") = 32' })
@Check({ name: 'fork_content_object_byteSize_check', expression: '"byteSize" > 0' })
@Check({ name: 'fork_content_object_state_check', expression: "state IN ('ready', 'deleting')" })
export class ForkContentObjectTable {
  @PrimaryColumn({ type: 'uuid', default: () => 'gen_random_uuid()' })
  id!: Generated<string>;

  @Column({ type: 'integer' })
  fingerprintVersion!: number;

  @Column({ type: 'text' })
  kind!: 'whole-file' | 'image-body';

  @Column({ type: 'text' })
  format!: string;

  @Column({ type: 'text' })
  fingerprint!: string;

  @Column({ type: 'text' })
  path!: string;

  @Column({ type: 'bytea' })
  fileSHA256!: Buffer;

  @Column({ type: 'bigint' })
  byteSize!: number;

  @Column({ type: 'text', default: 'ready' })
  state!: Generated<'ready' | 'deleting'>;

  @CreateDateColumn()
  createdAt!: Generated<Timestamp>;
}

/** 一个用户资产的完整文件版本；历史版本和回收站版本保留引用，不随其他用户删除而失效。 */
@Table('fork_asset_version')
@Unique({ name: 'fork_asset_version_assetId_revision_key', columns: ['assetId', 'revision'] })
@Index({ name: 'fork_asset_version_current_idx', columns: ['assetId'], unique: true, where: 'current' })
@Index({ name: 'fork_asset_version_content_idx', columns: ['contentId'] })
@Index({ name: 'fork_asset_version_file_sha256_idx', columns: ['fileSHA256', 'fileSize'] })
@Check({ name: 'fork_asset_version_revision_check', expression: 'revision > 0' })
@Check({ name: 'fork_asset_version_fileSHA1_check', expression: 'octet_length("fileSHA1") = 20' })
@Check({ name: 'fork_asset_version_fileSHA256_check', expression: 'octet_length("fileSHA256") = 32' })
@Check({ name: 'fork_asset_version_fileSize_check', expression: '"fileSize" > 0' })
export class ForkAssetVersionTable {
  @PrimaryColumn({ type: 'uuid', default: () => 'gen_random_uuid()' })
  id!: Generated<string>;

  @ForeignKeyColumn(() => AssetTable, { onDelete: 'CASCADE', onUpdate: 'NO ACTION', index: false })
  assetId!: string;

  @ForeignKeyColumn(() => ForkContentObjectTable, { onDelete: 'RESTRICT', onUpdate: 'NO ACTION', index: false })
  contentId!: string;

  @Column({ type: 'bigint' })
  revision!: number;

  @Column({ type: 'boolean', default: true })
  current!: Generated<boolean>;

  @Column({ type: 'bytea' })
  fileSHA1!: Buffer;

  @Column({ type: 'bytea' })
  fileSHA256!: Buffer;

  @Column({ type: 'bigint' })
  fileSize!: number;

  /** 元数据独立版本的无损恢复配方；整文件共用时允许为空。 */
  @Column({ type: 'bytea', nullable: true })
  recovery!: Buffer | null;

  @CreateDateColumn()
  createdAt!: Generated<Timestamp>;
}

/** 存量文件的版本化读取证据；失败、变化和待处理状态不能被解释为没有重复。 */
@Table('fork_content_index')
@Index({ name: 'fork_content_index_file_sha256_idx', columns: ['fingerprintVersion', 'fileSHA256'], where: "status='ready'" })
@Index({
  name: 'fork_content_index_lookup_idx',
  columns: ['fingerprintVersion', 'kind', 'fingerprint'],
  where: "status = 'ready'",
})
@Check({ name: 'fork_content_index_fingerprintVersion_check', expression: '"fingerprintVersion" > 0' })
@Check({ name: 'fork_content_index_status_check', expression: "status IN ('pending', 'ready', 'failed', 'changed')" })
@Check({ name: 'fork_content_index_kind_check', expression: "kind IN ('whole-file', 'image-body')" })
@Check({ name: 'fork_content_index_fileSHA1_check', expression: 'octet_length("fileSHA1") = 20' })
@Check({ name: 'fork_content_index_fileSHA256_check', expression: 'octet_length("fileSHA256") = 32' })
@Check({
  name: 'fork_content_index_check',
  expression: `status <> 'ready' OR (signature IS NOT NULL AND kind IS NOT NULL AND format IS NOT NULL AND fingerprint IS NOT NULL AND "fileSHA1" IS NOT NULL AND "fileSHA256" IS NOT NULL AND "checkedAt" IS NOT NULL)`,
})
export class ForkContentIndexTable {
  @ForeignKeyColumn(() => AssetTable, { primary: true, onDelete: 'CASCADE', onUpdate: 'NO ACTION', index: false })
  assetId!: string;

  @PrimaryColumn({ type: 'integer' })
  fingerprintVersion!: number;

  @Column({ type: 'text' })
  status!: 'pending' | 'ready' | 'failed' | 'changed';

  @Column({ type: 'text', nullable: true })
  signature!: string | null;

  @Column({ type: 'text', nullable: true })
  kind!: 'whole-file' | 'image-body' | null;

  @Column({ type: 'text', nullable: true })
  format!: string | null;

  @Column({ type: 'text', nullable: true })
  fingerprint!: string | null;

  @Column({ type: 'bytea', nullable: true })
  fileSHA1!: Buffer | null;

  @Column({ type: 'bytea', nullable: true })
  fileSHA256!: Buffer | null;

  @Column({ type: 'text', nullable: true })
  errorCode!: string | null;

  @Column({ type: 'timestamp with time zone', nullable: true })
  checkedAt!: Timestamp | null;
}

/** 按指纹规则版本维护全局启用门禁；迁移与进程启动均不得自动把 ready 设为 true。 */
@Table('fork_content_catalog')
@Check({ name: 'fork_content_catalog_fingerprintVersion_check', expression: '"fingerprintVersion" > 0' })
@Check({ name: 'fork_content_catalog_generation_check', expression: 'generation > 0' })
export class ForkContentCatalogTable {
  @PrimaryColumn({ type: 'integer' })
  fingerprintVersion!: number;

  @Column({ type: 'boolean', default: false })
  ready!: Generated<boolean>;

  @Column({ type: 'bigint', default: 1 })
  generation!: Generated<number>;

  @Column({ type: 'timestamp with time zone', nullable: true })
  verifiedAt!: Timestamp | null;
}
