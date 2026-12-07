# 邮件布局资源

Go API 的管理员邮件预览使用内嵌 HTML 布局，由原生 Go 完成变量替换、配置回退和预览区生成。请求期间不调用 Node、TypeScript API 或 worker 渲染。

`prepare-layouts.mjs` 只用于准备资源。参数依次为归属本任务的隔离栈状态目录、全新私有输出目录，均须为绝对路径。脚本核对冻结 worker 镜像、Compose 项目和卷归属后，只读调用原 EmailRepository，生成 7 份 HTML 布局、1 份测试邮件纯文本及来源收据。当前来源为 worker `cbcc339d`，具体镜像及原文件 SHA-256 记录在 `internal/adapters/email/assets/source.json`。

输出包含固定样式与命名插槽，没有可执行 JavaScript。资源更新后复制到 `internal/adapters/email/assets/`，再构建 Go API；资源随二进制嵌入，不增加镜像运行依赖。保留上游布局、来源通知和许可证说明，不能把生成的样式和版权说明当成自有原创内容。

动态行为对应原实现：正文变量按 lodash 规则转义，预览变量先替换再反复去标签，以 UTF-16 单元截断到 200，并补齐不可见字符。未知占位符保留；原对象原型属性按旧字符串表示处理，不执行函数。`album-update` 在空请求模板时回退到 `albumInviteTemplate`，这是已验证的原版行为。

`run-go-email-previews.mjs` 使用真实 HTTP 验证默认模板、显式模板、配置回退与恢复、HTML/Unicode 以及权限边界；`compare-email-preview-responses.mjs` 不归一化 HTML 或预览填充。SMTP 连接、TLS、认证和投递由独立专项验证，模板专项通过不能替代邮件发送验收。

`run-go-test-email.mjs` 在已归属 worker 的私有目录启动无转发能力的 SMTP 接收器。合成证书由宿主现有 openssl 准备，私钥只经 stdin 复制；运行镜像不增加 openssl 或 Node 依赖。接收器支持明文、STARTTLS、隐式 TLS、PLAIN/LOGIN/CRAM-MD5，以及无 AUTH、拒绝 QUIT 和 DATA 等测试模式。测试结束关闭连接和进程，删除证书、私有配置及测试用户；保留的证据不含 AUTH 原文或凭据。

r209 两端各 40 次 HTTP 请求通过，每端实际收到 11 封邮件。`compare-smtp-responses.mjs` 将随机 Message-ID 与真实 MIME 绑定，再对照独立冻结渲染器的 HTML/纯文本；MIME CRLF 解码为 LF，不声称随机头和边界逐字节一致。完整地址/URI 语法、可信自建 CA 正向验证、更多认证能力、并发/取消/超时与大消息故障仍待扩充，未向真实外部邮箱投递。
