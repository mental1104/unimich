# 通知队列四个业务主体（2026-12-08）

`NotifyUserSignup`、`NotifyAlbumInvite`、`NotifyAlbumUpdate`、`SendMail` 已实现 Go 应用、SQL、动态邮件布局、队列生产、Socket.IO Redis 发布和 SMTP inline 附件。35 场景，TypeScript 与 Go 各执行 70 次、合计 140 次通过；独立 Node 客户端核验实际数据库、完整邮件 HTML/纯文本、作业选项、房间事件及本地 SMTP 接收到的 MIME 内容。记录见 [notification-20261208.json](notification-20261208.json)。完整消费者和运行角色尚未接管。

## 原行为与提交边界

注册通知重新读取未删除用户，缺失返回 skipped，配置使用共享缓存，生成原 welcome 邮件后生产一次 SendMail。缺省、空及非空密码分别保留原结构；默认和自定义模板均由 Go 渲染，没有运行时 Node 依赖。

相簿通知按原未删除相簿、未删除收件人查询处理，不新增 owner/member 授权过滤。先提交本地通知并发布 on_notification，再决定是否发送邮件。这里的 data 保留原先 JSON.stringify 再经 Kysely JSON 插件写入后的 JSON 字符串；没有把它擅自改成 JSON 对象。

邀请在附件/配置前检查默认开启的 emailNotifications.enabled 与 albumInvite。更新则先取附件、强制刷新配置，再第二次读取收件人并检查 albumUpdate；验证了两次读取之间用户软删除以及停用邮件时缩略图查询仍可能失败的原顺序。用户停用邮件不会取消先前本地通知。

附件只在原 thumbnail 查询恰好返回一行时加入，保留编辑标记不参与筛选的规则；没有或多行时省略 imageAttachments。通知入队使用原单项 addBulk，无额外去重或重试。实际 SendMail 强制刷新 SMTP 配置，停用则 skipped；邮件替换、通知插入、事件和入队各自的失败不会回滚已经提交的前序结果。

邮件发送复用既有 Go SMTP 连接/TLS/认证实现，补充 multipart/related inline 附件。原 EmailRepository 虽接收 replyTo，实际 sendMail 没有传入该字段，本批保留这一行为。随机 Message-ID、MIME boundary 和发送时间由各实现生成，不当作跨实现逐字相等条件；接收器独立解码地址、subject、HTML、纯文本、附件 filename/CID/类型及 SHA-256 后比较。

附件在 SMTP 的 MAIL/RCPT/DATA 获准后读取和组装；构建失败直接关闭会话中断 DATA，不终结 DATA writer 发送半封邮件。附件缺失和 RCPT 拒绝分别验证，组合故障还检查 SMTP 550 优先于附件读取错误。MIME 按任意 filename 的扩展名推断，额外以 custom.png 实际接收比对 image/png，未把名称限定为 album-thumbnail。

## 实际验证

| 场景 | 覆盖内容 |
| --- | --- |
| 注册 | 默认/缺省/空密码、缺失或软删除用户、自定义模板、h1/ol/li/a 标题/有序列表/链接纯文本、两次执行间配置改变但缓存仍沿用 |
| 邀请 | 正常、无/多缩略图、缺失/软删除相簿或用户、全局/单项邮件停用、本地通知失败、真实缩略图查询失败、自定义 HTML、入队失败 |
| 更新 | 正常、偏好停用、停用但缩略图查询失败、div/br 自定义模板、二次读取用户已删除、配置刷新 |
| SMTP | 停用、普通发送、inline JPG/通用名 PNG 附件、DATA 拒绝、RCPT 拒绝、附件文件缺失及 RCPT 拒绝叠加缺失附件的错误优先级；所有地址使用 example.test，唯一接收器为本轮 loopback |
| 接收与回收 | 原始 MIME 独立解析，原 Socket.IO 房间/事件/公开 DTO，全部通知和实际队列回读，连接归还与专属容器/匿名卷清理 |

动态布局资源由冻结 r318 原 React renderer 生成，保留上游邮件内容与来源，按默认/自定义及密码/CID 分支存为纯 HTML/TXT。变量单次替换，HTML 正文按原规则转义。本批精确比较了特殊字符和 p/div/br/strong/b/h1/ol/li/a 自定义正文，保留标题大写、有序列表编号/缩进与链接无方括号的纯文本格式；任意复杂 HTML 的纯文本排版、所有异常偏好、多个收件人及特殊地址组合尚未穷举。本轮 SMTP 使用无认证 loopback，TLS/认证的原有适配未重跑；没有把接收器通过当成外部邮件服务器投递成功。

最小隔离 schema 不证明完整生产 schema、审计触发器、客户端接收、JobService 指标/失败通知/重试恢复、配置订阅和完整通知服务钩子已通过。原 album/user 查询中本业务不用的关联返回装配未复制；差分参照仍调用原完整仓库方法。

复现入口：`node server/test/compatibility/run-worker-notification.mjs`，GO 可指定工具链。PG network=none，Node/Valkey 只共享其 loopback；没有宿主端口、真实配置、图库挂载或外部 SMTP。基线 dev `697fd0e9c`、官方 v3.4.2，无上游同步、部署、API/迁移/安装身份变化、TypeScript 删除或目录提升。回退为撤回本批新增 worker_notification 文件、布局、查询及生成文件，无生产数据回退事项。
