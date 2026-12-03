// Package events 适配 Redis Socket.IO 跨进程事件、确认及 HLS 请求和结果关联。
// 此层保留现有 worker 的消息编码、超时和清理语义，不承担客户端路由或领域权限判断。
package events
