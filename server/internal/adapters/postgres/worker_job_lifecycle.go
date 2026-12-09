package postgres

import "context"

// WorkerJobAdminID 在ctx下执行原完整管理员及metadata读取后返回首个ID，不增加排序/limit或缓存。
// 无管理员返回nil；任一行解码/查询失败都返回错误，不能提前读到首行就跳过后续故障。
func (s *WorkerJobAdmins) WorkerJobAdminID(ctx context.Context) (*string, error) {
	rows, err := s.queries.WorkerJobAdmins(ctx)
	if err != nil {
		return nil, workerStoreFailure(err)
	}
	if len(rows) == 0 {
		return nil, nil
	}
	id := rows[0].ID
	return &id, nil
}
