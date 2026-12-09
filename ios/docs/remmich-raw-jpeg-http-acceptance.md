# RAW+JPEG 隔离 HTTP 证据

本轮18个真实业务请求及四次原片下载通过。合成CFA DNG为6768字节，独立FFprobe识别bayer_rggb16le、FFmpeg完整解码为9216字节RGB；348字节JPEG由同一RAW生成并验证。不是将文本改扩展名，也不是Photos或Adobe SDK认证。

对象固定为缓存镜像 `sha256:7310097df26f44abf163771913abd5cbfd5d6b93018a8adb66d2238b723ca223`，未构建或拉取。**其继承OCI revision/source标签不构成应用Git收据**，不能把标签c15当成本轮当前dev构建。以该精确镜像的HTTP行为为证，不扩大到新源码。

新project `remmich-raw-jpeg-20261125-ifb8p3` 使用全新数据库、Valkey、媒体及internal网络10.245.25.128/28，无宿主端口/外部网络。启动前实际核对全部bind仅位于新任务目录。curl只访问新server容器loopback的公开接口，新管理员及数据库凭据为随机合成值。

| 检查 | 实际结果 |
| --- | --- |
| 真实multipart | DNG/JPEG以octet-stream及原文件名上传，无deviceAssetId/deviceId |
| 部分存在 | 先仅DNG成功，precheck一份重复一份accept，随后补JPEG |
| fresh状态 | 五次IMAGE响应UUID/owner/nontrash/规范Base64 SHA1/isOffline=false均一致 |
| 双重复 | 两轮均返回两份对应的相同ID，没有忽略JPEG |
| 原片 | 四次GET original?edited=false与源逐字节、SHA256相同 |
| 既有Live关联 | 有效H264 MOV先上传，JPEG关联它；双图确认后motion链接未改，无PUT/PATCH/DELETE |
| 回收 | 本项目3容器、唯一网络及6个明文凭据已移除，源/结果/独立bind数据保留 |

DNG源/下载SHA256为 `a03d0b7407eaec78b987cb6b68132dfe7ef0ffa4960e11032b36d2a3d2ae62bd`，JPEG为 `0dd1a2bc52891c2ebf7d2d83bfc552b5dc6ad5f3574619f0e6e72660fb7d8948`。

证据根为 `/volume2/codex-home/mental1104/tmp/remmich-raw-jpeg-http-20261125.Ifb8P3/`。生成/解码/HTTP/独立审计脚本及evidence原始body、headers、summary、fixture-validation、边界、service.log、cleanup和independent-audit均保留。独立审计重读18响应、五次fresh、四次下载并二次确认项目不存在与脱敏。初次工具CFS限制失败及新库初始化/建表前查询警告原样记录；空Compose stdout日志不当启动收据。

客户端源码为775c6fc+00a2b2f，已正常合下一独立候选59e9102并通过380文件格式检查；36个新双原图场景及其它新Swift场景均未执行。本轮不证明Swift Worker/SQLite冷恢复/PhotoKit/iCloud、真实设备、当前dev镜像或RAW派生图处理；无生产操作。
