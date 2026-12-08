# 原生相册核心重构方向

状态：2026-12-03 第一阶段已实现并编译，验收未完成。已添加 ThumbnailEngine，并将单张照片 Cell 接入直接 UIKit 内容；首轮 65 项中 64 项通过（含全部 6 项新引擎测试），一条旧布局测试断言已按现有契约修正。最终复测因模拟器启动等待和资源压力中断，界面交互与真机性能仍未验收。详见 change.log。已有修复及回归证据保留。本阶段停止围绕当前混合照片 Cell 反复增加局部优化，先建立清晰的核心边界。

## 当前源码事实

| 层 | 已有实现 | 下一阶段问题 |
|---|---|---|
| 网格 | `TimelineSemanticCollectionController` / 自定义 UICollectionViewLayout | 单张 Cell 仍通过 UIHostingController 安装 TimelineAssetThumbnail，再桥接 NativeGridThumbnailView，渲染与业务观察仍有耦合 |
| 图片 | `MediaLibraryController`，Nuke ImagePipeline、合并请求、内存与磁盘缓存 | 来源判定、Photos 证据、预热、重试和 UI 生命周期职责分散 |
| 本地数据 | `SQLiteLibraryIndexStore` actor、`LibraryIndexSynchronizer`、后台同步协调器 | 已有本地基础，需明确网格快照和同步变更之间的单一发布接口，不能直接宣称所有浏览入口已完全本地化 |
| 预热 | `updateTimelineResidency`、IncrementalThumbnailPreloader、受限 source warmup | 需要统一可见需求、方向预热、并发预算和取消所有权 |
| 缓存 | Nuke ImageCache（当前主图片管线 96 MiB / 1200 项）、MediaDiskCache、LibraryThumbnailCache | 多种来源和持久缩略图入口需要统一键、预算与失效契约；现有容量并非最终调优结论 |

证据入口：

- `Remmich/Features/Photos/TimelineSemanticCollectionView.swift`：TimelineSemanticCollectionCell、setHostedContent、configureCell 单张路径。
- `Remmich/Features/Shared/Media/ImmichThumbnail.swift`：NativeGridThumbnail、NativeGridThumbnailView。
- `Remmich/Infrastructure/Media/MediaLibraryController.swift`：imageRequest、localPhotoImageRequest、updateTimelineResidency、makePipeline。
- `Remmich/Infrastructure/LibraryIndex/SQLiteLibraryIndexStore.swift`、`Remmich/Domain/LibraryIndex/LibraryIndexSynchronizer.swift`。
- `Remmich/Infrastructure/Media/MediaDiskCache.swift`、`Remmich/Infrastructure/LibraryIndex/LibraryThumbnailCache.swift`。

## 目标边界

```text
Immich 同步适配器 → 账户隔离的 SQLite 索引 → 不可变网格快照 → UICollectionView
                                              ↓ 可见需求/预热窗口
                                         ThumbnailEngine
                                      ↙         ↓          ↘
                                L1 已解码缓存  L2 磁盘缓存  来源适配器
                                                          Photos / Immich
```

SwiftUI 保留设置、备份、登录等外围业务。核心照片 Cell 直接使用 UIImageView 与 UIKit 叠层，只接收不可变展示值、图片交付和选择状态，不观察整个媒体控制器，不自行做来源发现、SQLite 查询或重试。分组封面、转场和查看器按后续阶段迁移，保留现有功能。

自研的是面向照片库的策略与契约：资产身份、来源有效性、需求合并、优先级、预热、预算和失效。初期沿用 Nuke 的传输、解码和缓存基础能力，通过适配器封装，避免同时重写全部基础设施。暂不引入 Metal。

## 引擎必须满足的契约

1. 缓存键包含账户命名空间、资产 ID、内容/编辑版本、目标像素尺寸档位、裁剪方式及适用的来源版本。连接切换不自动等于内容变化；运行期凭证和取消代际单独管理。
2. 可见、近邻预热和远处后台预取有明确优先级；采用有界队列、传输/解码预算和背压。已在执行的同键工作可合并并提升优先级；以设备测试确定预算，不先承诺固定并发数。
3. 每个消费者持有请求令牌。Cell 复用或离屏仅撤销自己的订阅；最后一个消费者退出才取消共享工作。交付核验资产键、Cell 绑定代际与账户权限，迟到回调不得覆盖其他照片。
4. L1 命中同步读取已准备好的图片；L2 读取、缩放与解码在主线程外执行。主线程仅安装图片和有限展示属性，不能在 Cell 配置中扫描整库、等待磁盘或请求网络。
5. 预热窗口按新增/移除集合更新，结合滚动方向与速度，并限制最大范围；移出窗口不误取消仍可见的消费者。内存压力下先收缩投机工作和可释放缓存。
6. 本地优先受来源授权约束。优先复用有效的本地图片，不绕过现有 Photos 身份、权限、账户和编辑版本检查；不能把本机关联待确认直接解释为允许服务器回退。Immich 是同步及远程资源后端，冷缓存仍可能需要异步取缩略图。
7. 同步先原子提交索引，再发布有版本的增量变更。网格消费已接受快照，连接抖动不清空可用快照；注销、撤权、删除和编辑必须使对应权限或内容失效。
8. 指标区分 L1/L2/Photos/网络来源、等待/读取/解码/交付耗时、重复工作、取消和内存峰值。诊断不编码原始资产 ID、凭据或个人媒体内容。

## 迁移顺序与验收

### 第一阶段：单张照片网格的完整纵向路径

- 建立 ThumbnailEngine 请求、订阅和就绪图片接口；业务来源适配器复用现有安全读取能力。
- 单张照片 Cell 改为直接 UIKit 展示，通过稳定图片键和请求令牌接入引擎。
- Cell 的选择状态、可访问性、视频/Live Photo 等标记、隐藏源和查看器转场图片桥接必须保留。
- 通过可切换入口保持旧实现可比较，先迁移单张路径，不同时重做全部日/月封面及业务页面。
- 同一批合成资产、相同图片尺寸和相同缓存条件，对照旧/新路径的配置耗时、白图持续时间、重复加载和内存。测试覆盖反向快速滚动、共享请求取消、旧图片迟到、权限/账号切换及内存压力。

### 第二阶段：索引与图片引擎的稳定发布接口

- 明确 SQLite 为已同步浏览数据的权威来源，补齐离线启动、增量更新、删除和编辑传播。
- 分离资产内容版本、连接代际与 Photos 授权，避免传输变化使整个展示索引撤回。
- 将预热及缓存预算统一到引擎，避免多个调用方各自创建预取任务。

### 第三阶段：真机规模验证和其他入口迁移

- 在同一照片库、固定路线、明确冷/热缓存和设备温度条件下测试，分别报告首屏、白图恢复、帧间隔、主线程工作、峰值内存和离线可用性。
- 模拟器验证生命周期和可重复功能；iPhone/iPad 真机验证流畅度。不能以编译或模拟器测试宣称媲美苹果相簿。
- 单张路径达到验收后再迁移分组封面及查看器相关请求；不以移除原有相册能力换取指标。

## Apple 参考

- [Browsing and Modifying Photo Albums](https://developer.apple.com/documentation/photokit/browsing-and-modifying-photo-albums)：UICollectionViewController、预热区域差集及资产身份核验。
- [Building high-performance lists and collection views](https://developer.apple.com/documentation/uikit/building-high-performance-lists-and-collection-views)：预取及图片准备。

上述参考说明设计方法，并不意味着第三方客户端可以复制苹果 Photos 的内部实现或性能保证。

## 第一阶段实现边界

- `ThumbnailEngine.swift`：统一可见/时间线预热消费者的请求合并、优先级、有界执行与取消所有权。底层解码、传输和缓存继续由 Nuke 适配器提供。
- `TimelineNativePhotoView.swift`：直接 UIKit 图片与标记、手势及场景按钮；不观察媒体控制器。
- `TimelineSemanticCollectionView.swift`：单张路径不再创建宿主根，保留既有布局及 viewer runtime 图片桥接；业务观察在控制器适配层完成。
- 分组封面及转场 chrome 尚未迁移。缓存持久格式、SQLite 发布接口与全量本地权威浏览尚未重做；自适应预算、像素尺寸统一分档和受控 A/B 性能验收仍是后续工作。
