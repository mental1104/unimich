package application

import (
	"context"
	"errors"
	"reflect"
	"testing"

	"github.com/mental1104/immich/server/internal/domain"
	"github.com/mental1104/immich/server/internal/ports"
)

// jobLifecycleBoundary 是仅供控制流单测使用的端口记录器；不冒充真实数据库/Redis验收。
// 只覆写错误监听者实际需要的通知写入，其他通知方法不应被本测试调用。
type jobLifecycleBoundary struct {
	ports.WorkerNotificationStore
	trace                           []string
	admin                           *string
	adminErr, createErr, publishErr error
	created                         *domain.NotificationCreate
}

// HandleWorkerJob 模拟不可恢复的业务错误，用于验证失败监听者异常仍会执行finally。
func (s *jobLifecycleBoundary) HandleWorkerJob(context.Context, ports.QueuedJob) (domain.WorkerJobOutcome, error) {
	s.trace = append(s.trace, "body")
	return "", errors.New("synthetic backup failure")
}

// JobStarted 记录活动量入口，验证它先于业务与错误通知。
func (s *jobLifecycleBoundary) JobStarted(context.Context, ports.QueuedJob) error {
	s.trace = append(s.trace, "start")
	return nil
}

// JobSucceeded 记录成功指标；本组失败输入不应到达这里。
func (s *jobLifecycleBoundary) JobSucceeded(context.Context, ports.QueuedJob, domain.WorkerJobOutcome) error {
	s.trace = append(s.trace, "success")
	return nil
}

// JobErrored 记录失败指标，只有前序监听者完成后才应执行。
func (s *jobLifecycleBoundary) JobErrored(context.Context, ports.QueuedJob, error) error {
	s.trace = append(s.trace, "failure-metric")
	return nil
}

// JobCompleted 记录finally回收，无论管理员/写入/发布何处失败都必须出现。
func (s *jobLifecycleBoundary) JobCompleted(context.Context, ports.QueuedJob) error {
	s.trace = append(s.trace, "complete")
	return nil
}

// WorkerJobSucceeded 记录引用监听；业务失败时不能触发它。
func (s *jobLifecycleBoundary) WorkerJobSucceeded(context.Context, ports.QueuedJob, domain.WorkerJobOutcome) error {
	s.trace = append(s.trace, "references")
	return nil
}

// WorkerJobAdminID 返回指定管理员或查询错误，逐次记录读取，避免缓存掩盖账号变化。
func (s *jobLifecycleBoundary) WorkerJobAdminID(context.Context) (*string, error) {
	s.trace = append(s.trace, "admin")
	return s.admin, s.adminErr
}

// WorkerCreateNotification 保存被测输入；createErr模拟事务失败，不记录已提交通知。
func (s *jobLifecycleBoundary) WorkerCreateNotification(_ context.Context, input domain.NotificationCreate) (domain.Notification, error) {
	s.trace = append(s.trace, "create")
	if s.createErr != nil {
		return domain.Notification{}, s.createErr
	}
	s.created = &input
	return domain.Notification{ID: "synthetic-notification"}, nil
}

// NotifyWorkerNotification 验证接收者与已提交身份；publishErr不会清除此前写入记录。
func (s *jobLifecycleBoundary) NotifyWorkerNotification(_ context.Context, owner string, item domain.Notification) error {
	if s.admin == nil || owner != *s.admin || item.ID != "synthetic-notification" {
		return errors.New("wrong notification recipient or identity")
	}
	s.trace = append(s.trace, "publish")
	return s.publishErr
}

// TestWorkerJobFailureLifecycle 检查六个实际执行器控制流，覆盖原非流水线吞错与监听者异常/finally差异。
// 此单测只验证顺序与通知输入；完整SQL、实际Socket.IO及原TS差分由隔离角色验证负责。
func TestWorkerJobFailureLifecycle(t *testing.T) {
	admin := "synthetic-admin"
	boundaryErr := errors.New("synthetic listener failure")
	for _, tc := range []struct {
		name, job string
		admin     *string
		failure   string
		trace     []string
		committed bool
	}{
		{"backup", "DatabaseBackup", &admin, "", []string{"start", "body", "admin", "create", "publish", "failure-metric", "complete"}, true},
		{"no-admin", "DatabaseBackup", nil, "", []string{"start", "body", "admin", "failure-metric", "complete"}, false},
		{"admin-failure", "DatabaseBackup", &admin, "admin", []string{"start", "body", "admin", "complete"}, false},
		{"create-failure", "DatabaseBackup", &admin, "create", []string{"start", "body", "admin", "create", "complete"}, false},
		{"publish-failure", "DatabaseBackup", &admin, "publish", []string{"start", "body", "admin", "create", "publish", "complete"}, true},
		{"ordinary-job", "FileDelete", &admin, "", []string{"start", "body", "admin", "failure-metric", "complete"}, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			boundary := &jobLifecycleBoundary{admin: tc.admin}
			switch tc.failure {
			case "admin":
				boundary.adminErr = boundaryErr
			case "create":
				boundary.createErr = boundaryErr
			case "publish":
				boundary.publishErr = boundaryErr
			}
			failures, err := NewWorkerJobErrorNotifications(boundary, boundary, boundary)
			if err != nil {
				t.Fatal(err)
			}
			listeners, err := NewWorkerJobLifecycle(boundary, boundary, failures)
			if err != nil {
				t.Fatal(err)
			}
			execution := NewWorkerExecution(boundary, listeners, nil, nil)
			queue := "databaseBackup"
			if tc.job == "FileDelete" {
				queue = "backgroundTask"
			}
			err = execution.Run(context.Background(), ports.QueuedJob{Queue: queue, Name: tc.job})
			if tc.failure != "" && !errors.Is(err, boundaryErr) {
				t.Fatalf("listener error lost: %v", err)
			}
			if tc.failure == "" && err != nil {
				t.Fatalf("ordinary non-pipeline error should be swallowed: %v", err)
			}
			if !reflect.DeepEqual(boundary.trace, tc.trace) {
				t.Fatalf("events = %v, want %v", boundary.trace, tc.trace)
			}
			if (boundary.created != nil) != tc.committed {
				t.Fatal("notification commit boundary changed")
			}
			if boundary.created != nil {
				value := boundary.created
				if value.UserID != admin || value.Type != "JobFailed" || value.Level != "error" || value.Title != "Job Failed" || value.Description == nil || *value.Description != "Job DatabaseBackup failed with error: synthetic backup failure" {
					t.Fatalf("notification input = %+v", value)
				}
			}
		})
	}
}
