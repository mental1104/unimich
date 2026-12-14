# 首页随机查询

首页保留固定种子的全库哈希与 UUID 顺序，每页 60 项，游标从上一页最后一个 ID 继续。权限、评级、普通相册排除和显式 ID 排除先用于基础候选，智能相册的复杂条件在候选排序之后检查。

种子请求经 randomExclusionPage 调用 randomSampleSQL。候选子查询按哈希及 ID 排序，用 OFFSET 0 保留边界。LATERAL 按候选主键读取所需 EXIF，并用原 addCollectionRules 核对所有规则。外层显式使用候选的同一排序，满足 LIMIT 后即可停止检查。参数继续绑定，NULL 命中及缺 EXIF 的规则行为沿用原实现。

未提供种子的旧请求及堆叠专用分支维持既有行为。此优化不预选有限的随机子集，不跨请求缓存匹配结果。智能规则排除率很高或结果不足一页时仍可能扫描较多候选。无需修改数据库配置或关闭即时编译。

search_random_test.go 在独立 PostgreSQL 上与旧查询逐页比对，测试须设置 UNIMICH_COLLECTION_TEST_URL。实际库回放与接口时延仅是低并发热缓存样本，不能作为 P95 保证。
