# AI 原生接入：先读取已保存结果

2026-11-25 16:24（Asia/Shanghai）。用户最新决定：**“ai能力先局限于读取入库的东西吧，等打磨好了再引入提问入口。”** 该决定覆盖前一轮立即接入原生 Copilot 聊天的安排。

## 本轮可见行为

先提供已保存项目、照片版本历史、完整建议报告、已有上传版本的评估，以及分析输入/标注图/成品图对照。已有结果在模型分析关闭时仍应可读；空记录、功能未配置、无权限、接口缺失与读取失败分别显示。刷新只重读已有资源，不触发生成或恢复任务。

首片复用 `fork/photo-edit-advice` 的项目、照片版本、版本详情及限定文件类型四类 GET。真实拥有文件是父 dev 的 `photo-edit-advice.controller.ts`、`photo-edit-advice.service.ts`、`photo-edit-advice.repository.ts`、`fork-photo-edit-version.table.ts` 与 `utils/photo-edit-advice.ts`。固定契约基线 `769e42317` 与 `b007d14d5` 的这些文件相同。

所有图片经当前账号鉴权头、同源精确路由读取，不使用报告中的任意 URL 或服务器路径。`files/original` 实际是定向、sRGB、最长 2400px 的分析输入，必须标为“分析输入”，不能当作图库原片或 RAW。未完成/失败版本只显示保存状态与实际可用文件，不因打开页面启动评估重试。

## 暂缓而非完成的能力

本轮不提供新会话、提问、发送消息、模型流式生成、Stop、生成修图、上传版本、评估重试、提交叠放或评审写入。它们保留为后续范围，待只读体验打磨后再按用户安排恢复，不能因当前不开放而记成已实现。

Copilot 当前 GET 历史只返回 id/title，没有读取完整保存正文的纯 GET 合同；POST 恢复会话可能构造运行上下文，不作为只读替代路径。若后续需要展示保存的聊天正文，须独立补纯读合同。受限评审目前是用户会话 HTML 快照，不能虚构 JSON 评分、批准或保存 API，也不能把未合 media-ai-analysis 工作区当可用服务能力。

## 已保存草稿与候选边界

- 原聊天客户端/DTO/SSE 草稿保存在独立 `d6c072d10c135a0df1e0caecb48c00fe3823baf3`。
- 原聊天 Store/View/Viewer 入口草稿保存在独立 `283232c1b1f001b9a04a2455a6bfdd499ed74c58`。

这两片未编译、未接完整依赖、未推送，不合入当前候选。新的只读 client/UI 两路都从前五项候选 `0d5b4d4` 创建，不继承聊天草稿。第一至五阶段的开发收口和 Draft PR12 不变；新增只读 Swift 尚未运行，统一验收欠项仍保留。

服务端读合同回归使用真实 Nest GET、真实 PhotoEditAdviceService 和每例独立的合成文件；认证身份、数据库与模型依赖为替身。它证明指定读链及禁止副作用断言，不代表真实数据库/模型/生产服务或原生客户端通过。

## 实际检查

固定父基线 `769e42317`，隔离 `codex/test-ai-results-readonly-contract` 工作区；Node24.22.1、既有冻结依赖 Vitest5.0.5、原 `server/test/vitest.config.mjs`。实际定向运行 `server/src/controllers/photo-edit-advice.readonly.spec.ts`：**12 项通过**，16:28:25 开始、4.02秒。覆盖四类 GET 的匿名拒绝、模型关闭仍可读存量、完整历史报告含旧 regions 缺省和上传评估的 nullable parent、五种私有文件字节/MIME、非法文件类型/未知版本、工作台本人可见 IMAGE 限制，以及 pending/failed 只读状态。

每例显式断言未调用版本 create/update、模型 analyzePhoto/photoImage/open/send/stop、media.importPhotoEdit 或 stack.create/appendPhotoEdit；finally 清理本例临时目录。实际服务读取 `report.json` 和私有文件，不用服务响应替身代替报告读取。同用途 JPEG 改用三种不同合成颜色，分析输入/预览/成品文件互换会失败；这两处同行发现的测试覆盖缺口已补，非已发现产品写入问题。完整服务端 `tsc --noEmit --incremental false` 通过，新增测试严格 ESLint（0 warnings）与 Prettier 通过。首轮两处 require-await 风格错误已改为显式 Promise.resolve 后重跑上述检查通过，未修改产品实现。

日志位于 `/volume2/codex-home/mental1104/tmp/remmich-ai-results-readonly-{http,typecheck,lint}-20261125.log`。没有真实数据库、模型、生产照片、Swift 执行或新 CI；前五项 Draft PR12 和父 gitlink 保持原状。
