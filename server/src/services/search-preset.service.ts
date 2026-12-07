import { ConflictException, Injectable, NotFoundException } from '@nestjs/common';
import type { SearchPresetDto, SearchPresetFolderDto, SearchPresetPositionDto } from 'src/dtos/search-preset.dto.js';
import { SearchPresetRepository } from 'src/repositories/search-preset.repository.js';

/** 处理个人条件登记的冲突和资源不存在语义；不执行搜索或绕过资产权限。 */
@Injectable()
export class SearchPresetService {
  /** @param repository 按用户隔离的登记存储。 */
  constructor(private readonly repository: SearchPresetRepository) {}
  /** @param userId 当前账号。@returns 当前账号的登记项。 */
  getAll(userId: string) {
    return this.repository.getAll(userId);
  }
  /** @param userId 当前账号。@param dto 新名称/条件。@returns 新项；重名409。 */
  async create(userId: string, dto: SearchPresetDto) {
    await this.checkFolder(userId, dto.folderId);
    const preset = await this.repository.create(userId, dto);
    if (!preset) throw new ConflictException('Search preset name already exists');
    return preset;
  }
  /** @param userId 当前账号。@param id 自有项ID。@param dto 新值。@returns 修改结果；不存在404，重名409。 */
  async update(userId: string, id: string, dto: SearchPresetDto) {
    await this.checkFolder(userId, dto.folderId);
    try {
      const preset = await this.repository.update(userId, id, dto);
      if (!preset) throw new NotFoundException('Search preset not found');
      return preset;
    } catch (error) {
      if (typeof error === 'object' && error !== null && 'code' in error && error.code === '23505')
        throw new ConflictException('Search preset name already exists');
      throw error;
    }
  }
  /** @param userId 当前账号。@param id 被移动的自有规则。@param dto 目标位置。@returns 原子移动完成；越权或过期锚点404，不覆盖任何条件。 */
  async move(userId: string, id: string, dto: SearchPresetPositionDto): Promise<void> {
    if (!(await this.repository.move(userId, id, dto))) throw new NotFoundException('Search rule position not found');
  }
  /** @param userId 当前账号。@returns 包含一级文件夹的规则目录。 */
  getCatalog(userId: string) {
    return this.repository.getCatalog(userId);
  }
  /** @param userId 当前账号。@param folderId 可省略或空，分别表示保留原位置或未分组。@returns 无；外部文件夹按不存在处理。 */
  private async checkFolder(userId: string, folderId?: string | null): Promise<void> {
    if (folderId && !(await this.repository.getFolder(userId, folderId)))
      throw new NotFoundException('Search folder not found');
  }
  /** @param userId 当前账号。@param dto 新名称。@param id 可省略表示新建，否则仅修改自有文件夹。@returns 文件夹；重名409，不存在404。 */
  async saveFolder(userId: string, dto: SearchPresetFolderDto, id?: string) {
    try {
      const folder = id
        ? await this.repository.updateFolder(userId, id, dto)
        : await this.repository.createFolder(userId, dto);
      if (!folder) throw new NotFoundException('Search folder not found');
      return folder;
    } catch (error) {
      if (typeof error === 'object' && error !== null && 'code' in error && error.code === '23505')
        throw new ConflictException('Search folder name already exists');
      throw error;
    }
  }
  /** @param userId 当前账号。@param id 自有文件夹。@returns 删除完成，内含规则保留；不存在404。 */
  async deleteFolder(userId: string, id: string): Promise<void> {
    if (!(await this.repository.deleteFolder(userId, id))) throw new NotFoundException('Search folder not found');
  }
  /** @param userId 当前账号。@param id 自有项ID。@returns 删除完成；不存在404。 */
  async delete(userId: string, id: string): Promise<void> {
    if (!(await this.repository.delete(userId, id))) throw new NotFoundException('Search preset not found');
  }
}
