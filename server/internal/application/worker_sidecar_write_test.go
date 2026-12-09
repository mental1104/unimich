package application

import (
	"context"
	"encoding/json"
	"errors"
	"github.com/mental1104/immich/server/internal/domain"
	"github.com/mental1104/immich/server/internal/ports"
	"os"
	"os/exec"
	"reflect"
	"testing"
)

// TestWorkerSidecarWriteFrozenRules 的 t 对照冻结实际 Luxon/截图函数，不从 Go 规则生成预期。
func TestWorkerSidecarWriteFrozenRules(t *testing.T) {
	// 参照在 TZ=UTC 捕获；用独立 Go 测试进程固定本地时区，不能修改同进程其他用例的 time.Local。
	if os.Getenv("UNIMICH_SIDECAR_RULE_TZ") != "UTC" {
		command := exec.Command(os.Args[0], "-test.run", "^TestWorkerSidecarWriteFrozenRules$")
		command.Env = append(os.Environ(), "TZ=UTC", "UNIMICH_SIDECAR_RULE_TZ=UTC")
		if output, err := command.CombinedOutput(); err != nil {
			t.Fatalf("Frozen timezone rule process failed: %v %s", err, output)
		}
		return
	}
	raw, err := os.ReadFile("testdata/worker-sidecar-write-rules.json")
	if err != nil {
		t.Fatal(err)
	}
	var rules struct {
		Dates []struct {
			Value string
			Zone  *string
			ISO   any
		}
		Screenshots []struct {
			Name        string
			Make, Model *string
			Match       bool
		}
	}
	if err := json.Unmarshal(raw, &rules); err != nil {
		t.Fatal(err)
	}
	if len(rules.Dates) != 11 || len(rules.Screenshots) != 45 {
		t.Fatal("Incomplete original sidecar reference")
	}
	for _, rule := range rules.Dates {
		if got := workerSidecarDate(rule.Value, rule.Zone); !reflect.DeepEqual(got, rule.ISO) {
			t.Fatalf("Date mismatch for zone %v: %v want %v", rule.Zone, got, rule.ISO)
		}
	}
	for _, rule := range rules.Screenshots {
		if got := workerGameScreenshot(rule.Name, rule.Make, rule.Model); got != rule.Match {
			t.Fatalf("Screenshot lock mismatch: %s make=%v got=%v want=%v", rule.Name, rule.Make, got, rule.Match)
		}
	}
}

// sidecarCancellationBoundary 只验证取消传播和不再解锁；不将此边界记录器称作真实 SQL/工具故障。
type sidecarCancellationBoundary struct {
	stage  string
	cancel context.CancelFunc
	trace  []string
}

// hit 在 stage 相同的边界取消父 ctx；记录调用顺序，调用方仍必须检查 ctx 才能停止后续副作用。
func (p *sidecarCancellationBoundary) hit(stage string) {
	p.trace = append(p.trace, stage)
	if p.stage == stage {
		p.cancel()
	}
}

// WorkerSidecarForWrite 提供固定日期编辑快照，ctx 是否取消由应用用例检查。
func (p *sidecarCancellationBoundary) WorkerSidecarForWrite(context.Context, string) (*ports.WorkerSidecarWriteAsset, error) {
	p.hit("asset")
	date := "2020-01-02T03:04:05Z"
	return &ports.WorkerSidecarWriteAsset{WorkerSidecarAsset: ports.WorkerSidecarAsset{ID: "1970", OriginalPath: "1970.jpg"}, Exif: ports.WorkerSidecarExif{DateTimeOriginal: &date}}, nil
}

// WorkerSidecarLocks 返回日期与描述锁，确保后续真实执行路径包含 source 读取。
func (p *sidecarCancellationBoundary) WorkerSidecarLocks(context.Context, string) ([]string, error) {
	p.hit("locks")
	return []string{"dateTimeOriginal", "description"}, nil
}

// SaveWorkerSidecar 只记录保存边界，不模拟文件/数据库已提交。
func (p *sidecarCancellationBoundary) SaveWorkerSidecar(context.Context, string, string) error {
	p.hit("save")
	return nil
}

// WorkerSidecarSource 返回普通文件名，取消后不得继续解锁。
func (p *sidecarCancellationBoundary) WorkerSidecarSource(context.Context, string) (*ports.WorkerSidecarSource, error) {
	p.hit("source")
	return &ports.WorkerSidecarSource{OriginalFileName: "1970.jpg"}, nil
}

// UnlockWorkerSidecarProperties 仅记录是否发生不应有的后续调用，不伪造数据库写入。
func (p *sidecarCancellationBoundary) UnlockWorkerSidecarProperties(context.Context, string, []string) error {
	p.hit("unlock")
	return nil
}

// WriteWorkerSidecarTags 记录工具调用边界并返回成功，取消不得被转换成 skipped/success。
func (p *sidecarCancellationBoundary) WriteWorkerSidecarTags(context.Context, string, map[string]any) (bool, error) {
	p.hit("write")
	return true, nil
}

// TestWorkerSidecarWriteCancellation 的 t 验证五个前序阶段取消后不再保存/解锁，也不返回业务成功。
func TestWorkerSidecarWriteCancellation(t *testing.T) {
	stages := []string{"asset", "locks", "write", "save", "source"}
	for index, stage := range stages {
		t.Run(stage, func(t *testing.T) {
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			probe := &sidecarCancellationBoundary{stage: stage, cancel: cancel}
			handler := NewWorkerSidecarWrite(probe, probe)
			outcome, err := handler.HandleWorkerJob(ctx, ports.QueuedJob{Queue: "sidecar", Name: "SidecarWrite", Data: json.RawMessage(`{"id":"1970"}`)})
			if !errors.Is(err, context.Canceled) || outcome == domain.WorkerJobSuccess || !reflect.DeepEqual(probe.trace, stages[:index+1]) {
				t.Fatalf("Cancellation mismatch: %v %v %v", outcome, err, probe.trace)
			}
		})
	}
}
