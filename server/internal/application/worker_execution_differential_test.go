package application_test

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"reflect"
	"strings"
	"testing"

	"github.com/mental1104/immich/server/internal/application"
	"github.com/mental1104/immich/server/internal/domain"
	"github.com/mental1104/immich/server/internal/ports"
)

// executionCase 是共享夹具中的固定执行边界和注入失败点，不包含可执行脚本。
type executionCase struct {
	HandlerPermanent     bool
	ID, Queue, Name      string
	Data                 json.RawMessage
	Outcome              *string
	Attempt, MaxAttempts int64
	HandlerError         bool
	FailAt               string
}

// executionResult 是原方法与 Go 用例共同产生的调用顺序和最终错误身份。
type executionResult struct {
	ID        string   `json:"id"`
	Trace     []string `json:"trace"`
	Error     string   `json:"error"`
	Permanent bool     `json:"permanent"`
}

// executionRecorder 实现边界记录器；只用于对照执行控制流，不代替生产事件与数据库适配器。
type executionRecorder struct {
	input executionCase
	trace []string
}

// record 按真实发生顺序记录 action/details，在夹具指定边界抛出确定错误。
func (r *executionRecorder) record(action string, details ...string) error {
	r.trace = append(r.trace, strings.Join(append([]string{action}, details...), "|"))
	if r.input.FailAt == action {
		return errors.New("injected " + action)
	}
	return nil
}

// HandleWorkerJob 记录处理器边界，返回夹具中的原结果或确定错误，不执行业务写入。
func (r *executionRecorder) HandleWorkerJob(_ context.Context, _ ports.QueuedJob) (domain.WorkerJobOutcome, error) {
	if err := r.record("handler"); err != nil {
		return "", err
	}
	if r.input.HandlerPermanent {
		return "", &domain.UnrecoverableJobError{Message: "injected handler"}
	}
	if r.input.HandlerError {
		return "", errors.New("injected handler")
	}
	if r.input.Outcome == nil {
		return "", nil
	}
	return domain.WorkerJobOutcome(*r.input.Outcome), nil
}

// JobStarted 记录原开始事件，不创建其他任务。
func (r *executionRecorder) JobStarted(context.Context, ports.QueuedJob) error {
	return r.record("event:start")
}

// JobSucceeded 记录原成功事件及原状态，空返回值保持独立分支。
func (r *executionRecorder) JobSucceeded(_ context.Context, _ ports.QueuedJob, status domain.WorkerJobOutcome) error {
	value := string(status)
	if value == "" {
		value = "<unset>"
	}
	return r.record("event:success", value)
}

// JobErrored 记录发送给错误监听器的原错误文本。
func (r *executionRecorder) JobErrored(_ context.Context, _ ports.QueuedJob, cause error) error {
	return r.record("event:error", cause.Error())
}

// JobCompleted 记录 finally 事件；夹具可使其失败以验证错误覆盖。
func (r *executionRecorder) JobCompleted(context.Context, ports.QueuedJob) error {
	return r.record("event:complete")
}

// StartWorkerTask 记录精确资产/阶段，验证 metadata 与普通任务的阶段映射。
func (r *executionRecorder) StartWorkerTask(_ context.Context, task domain.WorkerTaskRef) error {
	return r.record("ledger:start", task.AssetID, task.Stage)
}

// FinishWorkerTask 区分 success 与 skipped 的终态边界。
func (r *executionRecorder) FinishWorkerTask(_ context.Context, task domain.WorkerTaskRef, outcome domain.WorkerJobOutcome) error {
	return r.record("ledger:finish", task.AssetID, task.Stage, string(outcome))
}

// FailWorkerTask 记录 queued 重试或最终失败，不访问外部存储。
func (r *executionRecorder) FailWorkerTask(_ context.Context, task domain.WorkerTaskRef, _ error, retrying bool) error {
	action := "ledger:fail"
	if retrying {
		action = "ledger:retry"
	}
	return r.record(action, task.AssetID, task.Stage)
}

// AfterWorkerJob 记录 onDone 调用边界；具体下游任务语义另行验收。
func (r *executionRecorder) AfterWorkerJob(context.Context, ports.QueuedJob, domain.WorkerJobOutcome) error {
	return r.record("followup")
}

// TestWorkerExecutionAgainstTypeScript 对照冻结 worker 内实际 JobService 的共享夹具输出，不手写期望调用序列。
func TestWorkerExecutionAgainstTypeScript(t *testing.T) {
	expectedPath := os.Getenv("UNIMICH_WORKER_EXECUTION_EXPECTED")
	if expectedPath == "" {
		t.Skip("Run frozen TypeScript worker execution harness")
	}
	inputBytes, err := os.ReadFile("/tmp/worker-execution-cases.json")
	if err != nil {
		t.Fatal(err)
	}
	var cases []executionCase
	if err := json.Unmarshal(inputBytes, &cases); err != nil {
		t.Fatal(err)
	}
	expectedBytes, err := os.ReadFile(expectedPath)
	if err != nil {
		t.Fatal(err)
	}
	var baseline struct {
		Cases                []executionResult
		OriginalMethodSHA256 string
	}
	if err := json.Unmarshal(expectedBytes, &baseline); err != nil {
		t.Fatal(err)
	}
	if len(cases) != len(baseline.Cases) || len(cases) < 40 || len(baseline.OriginalMethodSHA256) != 64 {
		t.Fatal("Incomplete original execution baseline")
	}
	for i, input := range cases {
		t.Run(input.ID, func(t *testing.T) {
			recorder := &executionRecorder{input: input}
			execution := application.NewWorkerExecution(recorder, recorder, recorder, recorder)
			err := execution.Run(context.Background(), ports.QueuedJob{Queue: input.Queue, Name: input.Name, Data: input.Data, Attempt: input.Attempt, MaxAttempts: input.MaxAttempts})
			actual := executionResult{ID: input.ID, Trace: recorder.trace}
			if err != nil {
				actual.Error = err.Error()
			}
			var permanent *domain.UnrecoverableJobError
			actual.Permanent = errors.As(err, &permanent)
			if !reflect.DeepEqual(actual, baseline.Cases[i]) {
				t.Fatalf("Control flow mismatch:\nactual=%+v\noriginal=%+v", actual, baseline.Cases[i])
			}
		})
	}
}

func TestEmptyVideoFinishesSkippedWithReason(t *testing.T) {
	outcome := string(domain.WorkerJobNoStreams)
	rec := &executionRecorder{input: executionCase{Outcome: &outcome}}
	execution := application.NewWorkerExecution(rec, rec, rec, rec)
	err := execution.Run(context.Background(), ports.QueuedJob{Queue: "thumbnailGeneration", Name: "AssetGenerateThumbnails", Data: json.RawMessage(`{"id":"sample"}`)})
	if err != nil || !reflect.DeepEqual(rec.trace, []string{"event:start", "ledger:start|sample|thumbnail-generation", "handler", "event:success|skipped", "ledger:finish|sample|thumbnail-generation|no-media-streams", "followup", "event:complete"}) {
		t.Fatalf("unexpected result %v %v", err, rec.trace)
	}
}
