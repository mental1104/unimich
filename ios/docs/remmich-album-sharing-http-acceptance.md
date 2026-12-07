# 共享相簿成员公开 HTTP 验收

2026-11-25 12:41:29–12:41:53（Asia/Shanghai），独立curl客户端容器经server DNS调用公开HTTP，实际68请求、340断言全部通过。340是身份/状态/成员集合等断言数，不是独立业务用例数。本次只用合成账号和空相簿，不调用内部service、不直接写SQL。

| 场景 | 实际协议结果与后读证据 |
| --- | --- |
| owner创建、添加editor/viewer | POST201、PUT200；三个身份fresh详情和列表核完整成员 |
| viewer添加/改角色/移除他人 | 均400，fresh成员不变 |
| editor改viewer角色、owner改回 | 均204，fresh完整角色集合一致 |
| 修改首owner角色、末owner退出 | 均400，owner与相簿保留 |
| viewer以真实UUID退出 | 204，其他成员仍可读；退出者列表空、详情400 |
| editor直接添加owner | 400，成员不变 |
| editor重新分享/移除viewer | 200/204，fresh确认加入和移出 |
| editor以真实UUID退出 | 204，最终相簿及唯一owner仍在 |
| 未认证读取 | 401 |

全部实际Album响应不含ownerId，albumUsers首项为owner。这独立支持df816a5/b835a74兼容解码。成员身份必须按user.id/role查找：viewer读取时可排第三；同为editor时auth才优先到第二。现行schema的“第二项总是auth”描述强于实际查询，不据此修改官方API/SDK。固定main a4dc775与dev8b0fd382的成员service/ACL/requireAccess及role→auth→name排序片段一致；源码比较不是镜像Git来源证明。

## 隔离与产物身份

- 项目remmich-album-sharing-20261125-key7dr；全新DB/Valkey/media/config，internal 10.245.25.144/28，创建前验无既有IPAM/宿主route重叠；无host ports/external/生产挂载。
- 独立client为read-only容器、任务UID1026/GID100，仅挂自己的client目录，无DB凭据/媒体挂载；全部HTTP由client发出，没有进入server运行客户端。
- 精确server/client镜像：sha256:7310097df26f44abf163771913abd5cbfd5d6b93018a8adb66d2238b723ca223。
- DB：sha256:178719aeb38df6f0ce8edc1d8320008379fcf04eb3444e76419cc98d9861e331；Valkey：sha256:726dea3590a895d94203fe918b97ae2af8f609f04675590be0070cf64797ba88。
- 仅使用缓存镜像字节；OCI的c15修订标签属于base-images，不是当前应用dev构建收据。没有为本次构建/拉取/部署镜像。

首轮独占项目g0wnvb的默认root客户端无法写NAS0700输出目录，curl23原证据保留；ping可能已到达，成员业务尚未开始。显式任务UID探测200后先精确回收首轮全部四容器/网络，再创建第二轮全新项目和DB；未扩大目录权限。

第二轮采集日志后精确down，cleanup-receipt和最终独立审计都确认0容器、0网络、0本次明文秘密文件，20份凭据/私有请求已删，client为空。156份证据的秘密审计无发现、Cookie头已脱敏；原业务正文/状态未为匹配断言而改写。私有任务目录保留合成DB恢复资料，无运行挂载。

## 原始证据与边界

证据根目录：/volume2/codex-home/mental1104/tmp/remmich-album-sharing-http-20261125.KeY7dR/。REPORT.md为独立简报；evidence/result.json、http-requests.json、assertions.json及每请求/响应保存原结果；album-projection-observations.json有41份实际相簿投影。source-contract.json固定源码，image-provenance.json明确产物来源；network-preflight、两个实际container-boundary、service-logs、cleanup-receipt及final-audit保存隔离/回收及SHA256清单。

本次没有真实照片、Swift、SwiftUI、签名设备、公开链接管理或当前dev镜像验收；不把独立HTTP当客户端Store/fixture运行。客户端共享8786762/41场景和公开链接612e0c3/56场景仍需自己的Swift/CI。生产、官方mobile、API/schema、仓库及CI均未被测试过程修改。
