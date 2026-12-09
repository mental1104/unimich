// Package postgres 以 pgx 和 sqlc 实现持久化与事务边界，并转换数据库类型和领域模型。
// 不自动建表或重写历史迁移；事务提交、取消和错误分类由适配器显式处理。
package postgres
