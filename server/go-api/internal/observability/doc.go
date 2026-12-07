// Package observability 提供普通文本/可选 JSON 日志、请求编号、请求与 SQL 耗时和异步交接记录。
// 不记录请求正文、认证头或 SQL 参数，不改变协议、队列数据或业务结果；不冒充完整分布式追踪。
package observability
