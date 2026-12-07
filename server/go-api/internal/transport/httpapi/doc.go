// Package httpapi 承担兼容现有客户端的 HTTP 路由、DTO、认证提取、错误序列化和流式响应。
// 此层调用 application，不直接访问 pgx、Redis 或媒体目录；业务权限仍在应用用例校验。
package httpapi
