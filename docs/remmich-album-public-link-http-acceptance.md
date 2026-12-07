# 相簿公开链接独立 HTTP 验证记录

2026-11-25 13:22:53–13:23:19（Asia/Shanghai），独立curl容器经server DNS公开API完成**82请求、546断言，全部通过**。546为状态、身份、七字段和fresh结果断言数，不是546个独立业务用例。仅使用三个合成账号、一个空相簿和三条本次创建并撤销的链接，没有媒体上传/下载或生产修改。

| 场景 | 实际协议及后读结果 |
| --- | --- |
| owner/editor创建自己的ALBUM链接 | POST201，回执缺album；fresh GET和本人列表200确认所属相簿及七字段 |
| viewer创建、非创建者读取/修改/撤销 | 创建400；他人管理400，fresh已有链接不变；管理入口不允许guest身份时403 |
| 保留/修改/显式清除选项 | PATCH200，description/password/slug/expiresAt/allowUpload/allowDownload/showMetadata逐项fresh核对；四个nullable字段可清null |
| 仅改描述而省略slug | slug实际清为null，其余未提交字段保留，因此客户端完整提交七字段 |
| 创建时隐藏元数据并允许下载 | POST规范化为禁下载；PATCH允许保留隐藏元数据/允许下载组合，二者不可共用强制禁下载规则 |
| 创建者从editor降为viewer | 新建400；自己的旧链接仍可PATCH200/DELETE204，fresh详情/列表验证；相簿owner也不能代管他人链接 |
| guest密码 | me无Cookie401、错密码401、正确登录201/有Cookie200；换密码后旧Cookie/密码均401；清密码后无Cookie200 |
| 过期与撤销 | guest key401；清expiry恢复200；最终全部DELETE204后原key带旧Cookie仍401、详情400、列表空 |
| 最终业务产物 | 原空相簿GET200，三个成员保留；没有照片或相簿DELETE |

## 必须保留的结论边界

同一受密码保护链接的有效key，不带Cookie直接GET合成空相簿详情，本次返回200。因此只能称`shared-links/me`的密码流程通过，不能泛称所有相簿/媒体入口统一受密码门控制。未验证单照片/缩略图/原片的对应行为，不据此推导全资产权限结论。

三个访问bool已证明持久化和创建规范化；没有真实guest上传/原片下载请求，不能称访问flag的上传/下载执法通过。客户端612/075的Store、SwiftUI、剪贴板、账号代际与设备测试没有由本轮执行，57个声明场景仍未运行。

## 版本与隔离

- 固定server/client镜像：sha256:7310097df26f44abf163771913abd5cbfd5d6b93018a8adb66d2238b723ca223。
- DB镜像sha256:178719aeb38df6f0ce8edc1d8320008379fcf04eb3444e76419cc98d9861e331，Valkey镜像sha256:726dea3590a895d94203fe918b97ae2af8f609f04675590be0070cf64797ba88；只用缓存字节，无构建/拉取/部署。
- OCI revision/source属于immich-app/base-images，**不是当前App dev Git构建收据**。固定main a4dc775和父dev4af6a3a的十组controller/service/DTO/ACL片段一致，只作源码合同对照。
- 独占project remmich-album-public-link-20261125-zntx7f；全新DB/Valkey/media/config及internal网络10.245.25.160/28，启动前无IPAM/route重叠，无host端口/external/生产挂载。
- 独立client只读容器，UID1026:GID100，仅挂本次client目录，无DB凭据或媒体挂载；不是进入server容器调用内部service或SQL。

## 脱敏、清理与原始收据

key、密码、slug、accessToken及Cookie在生成时登记脱敏；curl通过0600私有header/body/jar携带，公开报告不存可访问URL或实际密钥。响应正文秘密替换为REDACTED，Set-Cookie整头移除。

37份私有文件已删除。归档脱敏服务日志后精确移除四容器及网络；再以network-none、仅三个本次runtime挂载的短命清理容器删除DB/WAL、Valkey和media并恢复1026:100/0700。清理容器也已移除。最终审计实际确认项目容器/网络/凭据0，client/DB/redis/media空，187份证据的秘密/Bearer模式发现0；不宣称介质取证级安全擦除。

原始根：/volume2/codex-home/mental1104/tmp/remmich-album-public-link-http-20261125.ZNTX7F/。REPORT.md、evidence/result.json、http-requests.json、assertions.json及各请求/响应是实际协议证据；source-contract/image-provenance为源码与镜像来源；approved-compose-boundary/container-boundary/network-preflight为隔离边界；service-logs/cleanup-receipt/runtime-cleanup-receipt/final-audit为回收及清单。执行脚本后补清理finally和Cookie分项登记，没有因此重跑HTTP；重跑须使用新目录/project/DB/凭据。

本记录不修改服务端、官方mobile、API/schema、生成SDK或CI。后续客户端0752429仅修POST/PATCH规范化区分；其Swift/界面与整套项目验收按用户最新决定统一放到末尾。
