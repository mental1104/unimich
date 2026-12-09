// Package jobqueue 实现与现有 TypeScript worker 兼容的任务投递及队列管理。
// 队列名、payload、jobId、去重、重试和终态必须通过真实互操作验证，不自行拼接 Redis 队列。
package jobqueue
