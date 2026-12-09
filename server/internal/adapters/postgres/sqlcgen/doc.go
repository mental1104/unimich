// Package sqlcgen 保存 sqlc 1.31.1 根据离线 schema 和手写 SQL 生成的数据库模型与查询。
// 通过 pgx/v5 执行真实查询；应用层不直接导入本包，也不手写覆盖生成产物。
package sqlcgen
