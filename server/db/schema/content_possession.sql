-- 免传按完整文件摘要寻找内部候选；索引不构成公开存在查询。
CREATE INDEX fork_asset_version_file_sha256_idx ON public.fork_asset_version ("fileSHA256","fileSize");
CREATE INDEX fork_content_index_file_sha256_idx ON public.fork_content_index ("fingerprintVersion","fileSHA256") WHERE status='ready';
