# Remmich upload/backup contract evidence — 2026-11-24

后续证据：本初始源码核查完成后，已获授权建立全新隔离环境并实际执行31次公开HTTP请求，见[真实HTTP验收](remmich-backup-http-acceptance.md)。下方“本轮0HTTP”和62623eb缺少motion回读均保留为19:05历史；该缺口已在d21356d及后续候选加入fresh motion验证，实际服务端坏状态也已复现。未执行Swift或PhotoKit，不能把源码谓词对照当客户端端到端通过。

本轮只读核查，时间锚点 2026-11-24 19:05 Asia/Shanghai。服务端源码：`71540b42c96de91ce7fd147ac39483aebb0d7b35`，工作区 `/volume2/code/worktrees/immich-nas-dev/remmich-client`，`dev`，无本轮修改。客户端候选固定 `62623eb`，从 `/volume2/code/worktrees/immich-nas-dev/remmich-parallel-integration` 用 `git show` 读取，不修改其状态。采用 `service-blackbox-validation` 技能，但没有条件执行 HTTP 黑盒。

## 实际环境结论

- `docker ps`、`docker ps -a --filter name=immich` 只发现生产 `immich_server` 在提供 Immich HTTP（镜像 `immich-server:asset-menu-20261124-r1`）；没有运行的 `immich-e2e-server`/`immich-e2e-postgres`/`immich-e2e-redis` 或已确认隔离上传服务。
- 不对生产端点发请求，不读生产图库，不启动停止的旧备份容器，不清队列、不迁移、不创建新环境。
- `e2e/test-assets` 当前为空，`e2e/src/utils.ts:721` 会因缺少 albums 夹具直接报错。
- 官方 e2e `setupTests` 会执行 `utils.resetDatabase()`；`e2e/src/utils.ts:179–212` 构造 TRUNCATE ... CASCADE。不能将测试 URL/数据库配置改指生产来赶验收。
- 因此，本轮公开 HTTP 上传/下载/回收站调用数为零；没有测试执行通过的结论。容器健康只用于识别边界，不作为备份验收。

## 服务端契约与候选行为

| 能力 | 服务端源码证据 | 候选62623eb对照 | 验收状态 |
| --- | --- | --- | --- |
| 原片上传 | `server/src/controllers/asset-media.controller.ts:60–99`：POST /assets，multipart，asset.upload；201 created，200 duplicate。`server/src/dtos/asset-media.dto.ts:38–60` 要求 fileCreatedAt/fileModifiedAt，文件字段 assetData，允许 isFavorite/visibility/livePhotoVideoId。 | `LibraryMutationClient.swift:413–472`：SHA1分块计算，先预检；multipart临时文件、原始文件分块复制、x-immich-checksum；识别created/duplicate；worker另读主体核ID/owner/type/!isTrashed。 | 静态对齐，未实际上传或下载比对SHA256。 |
| 查重 | `asset-media.controller.ts:233–246`：POST /assets/bulk-upload-check，200。`asset-media.service.ts:683–717`：当前用户范围，SHA1 hex/base64，echo id；重复返回reject/duplicate/assetId/isTrashed。`asset.repository.ts:741–773` 保留deletedAt并在启用Fork时兼容目标外部库内容指纹。 | `LibraryMutationClient.swift:417–432`：单项随机correlation，唯一匹配，isTrashed:true拒绝，不盲目重传。 | 静态对齐；未跑真实重复网络请求。 |
| Apple逻辑配对 | `asset-media.service.ts:379–397` 要求动态资产asset.update权限；`asset.util.ts:145–162` 核存在/VIDEO，必要时隐藏动态资产；仍以既有livePhotoVideoId关联。 | worker:69–102：先motion(hidden)，持久化UUID，再still引用它；created/duplicate主体都回读并精确核配对，不把motion-only算成功。 | 逻辑源码对齐；有效MOV、PhotoKit资源、Apple Live Photo播放未验证。 |
| 回收站重复 | `bulkUploadCheck:689–702` 使用deletedAt产生isTrashed；普通上传查重与Fork外部内容查重条件不同，不能靠上传200代替回收站确认。 | client:427–430抛trashedDuplicate；worker:91–99还拒绝主体isTrashed及配对不符，失败暂停后续工作。 | 缺少现有公开HTTP“trash→bulk-check→不上传”的组合证据；本轮未执行。 |
| Fork行为 | `asset-media.service.ts:195–260` 根据显式配置选择目标外部库，否则原路径；`iphone-backup.service.spec.ts:552–589` 覆盖上传暂停、照片模式503和逻辑配对。 | worker对503/未知结果不计成功、不自动重试；配置开关不由客户端修改。 | 未读取/更改生产开关；不能由源码推断生产允许视频或Live Photo。 |

候选文件完整路径分别在集成 worktree 的 `Unimich/Infrastructure/Management/LibraryMutationClient.swift`、`PhotoBackupWorker.swift`。服务端上表路径均相对于上述服务端 worktree；行号固定于所列SHA。

## 现有测试能证明什么

- `e2e/src/specs/server/api/asset.e2e-spec.ts:668–950` 有真实文件格式上传、等待assetUpload、回读EXIF/类型；`:949–960` 有duplicate；`:998–1034` 有Android嵌入motion photo提取后视频checksum对照。源码存在不等于本轮执行通过；夹具当前缺失。
- 同文件`:341–370` 覆盖禁止照片当motion、跨用户motion拒绝、链接；`:535–583` 覆盖逻辑关联及共享motion删除规则。然而`.mp4`默认通过 `e2e/src/utils.ts:354` 的 `makeRandomImage()` 产生PNG字节（`:537`也显式如此），不是有效视频上传/转码证明，更不是iOS Live Photo播放证明。删除用例含force永久删除，只能在真正隔离环境运行，不能直接拿到生产验收。
- `server/src/services/asset-media.service.spec.ts:478–568` 是mock仓库的Live Photo/权限/隐藏单测；`:898–970` 是hex/base64及accept/reject查重单测，没有isTrashed:true的公开HTTP组合验收。
- `server/test/medium/specs/services/asset-media.service.spec.ts:25–70` 调服务方法，真实部分仓库，mock Storage/Event/Job；不是经过HTTP multipart/interceptor的黑盒。
- `server/test/medium/specs/services/iphone-backup.service.spec.ts:70–83,165` 创建临时文本/字节并直接调用sut.uploadAsset；`:564–574` 证明外部库两组件及关联，但motion字节可以只是合成文本。`:608–626` 区分预检和完整接收后查重日志，仍不是客户端上传通过。
- `server/test/medium/specs/services/iphone-backup-upload.spec.ts` 有合成HEIC/PNG/JPEG和真实文件/数据库的捕获、恢复、校验和冲突测试，但Event/Job等替身与直接service调用不能覆盖公开上传流、真实队列终态或iOS客户端。

## 明确的额外边界

源码推断、未运行复现：worker最终回读still，核其owner/type/!isTrashed和motion UUID，但未回读motion当前状态。服务端owner权限/getById/onBeforeLink不排除deletedAt。因此需补“motion预检成功后，被其他客户端移入回收站，再链接/复用still”的隔离并发场景；现有证据不能证明最终两个组件都可用。普通isTrashed:true预检分支已由候选拒绝。此项不代表本轮确认了运行故障，也不授权扩大今晚冻结候选。

## 下次最小隔离验收

1. 使用独立Docker project、独立PostgreSQL/Valkey/媒体目录和测试账号，固定服务端镜像提交；不挂生产照片、数据库、队列或外部库路径。不运行会resetDatabase的e2e，除非确认目标仅此独立数据库。
2. 准备有效的小PNG/JPEG和可解码MP4/MOV合成文件；独立记录字节数、SHA1及SHA256。逻辑配对与真正Apple带配对元数据的Live Photo分开计项。
3. 外部进程curl走公开API：预检accept→POST原片→201/ID→GET详情及原片下载→SHA256/大小一致；视频另外等真实媒体队列终态并核可解码产物。
4. motion先hidden上传→still带livePhotoVideoId上传→GET两者ID/owner/type/visibility/isTrashed/关联；原片下载两份均核摘要。重复预检应reject同ID/isTrashed:false，不发送第二份原片POST。
5. 独立普通照片移入回收站（非永久删除）→预检isTrashed:true→候选应拒绝且不恢复、不重传；另测motion状态在途中变化及配对不符，记录明确失败而非成功空队列。
6. 只有上述公共HTTP及产物通过，才运行同候选Swift客户端/worker并做iPhone15 Pro、iPad Pro2022验收。保存原请求/状态/脱敏响应、下载摘要、测试账号ID、镜像SHA和范围内日志；这仍不替代PhotoKit/iCloud/签名设备操作验证。

本轮没有代码、工作流、CI触发、push、生产或测试环境写入；只写此临时证据文档。
