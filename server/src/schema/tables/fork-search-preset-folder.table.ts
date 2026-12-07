import { Column, ForeignKeyColumn, PrimaryColumn, Table, Unique } from '@immich/sql-tools';
import { UserTable } from 'src/schema/tables/user.table.js';

/** 当前账号的一级搜索规则文件夹；无父文件夹字段，不关联原片目录。 */
@Table('fork_search_preset_folder')
@Unique({ columns: ['userId', 'name'] })
export class ForkSearchPresetFolderTable {
  @PrimaryColumn({ type: 'uuid' })
  id!: string;
  @ForeignKeyColumn(() => UserTable, { onDelete: 'CASCADE', onUpdate: 'CASCADE', index: false })
  userId!: string;
  @Column({ type: 'text' })
  name!: string;
}
