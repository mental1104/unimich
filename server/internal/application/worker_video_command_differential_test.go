package application

import (
	"encoding/json"
	"github.com/mental1104/immich/server/internal/ports"
	"os"
	"reflect"
	"testing"
)

// TestWorkerVideoCommandOriginal 用冻结原类产生的完整参数和错误核对Go，合成设备列表不代表硬件或业务验收。
func TestWorkerVideoCommandOriginal(t *testing.T) {
	if os.Getenv("UNIMICH_WORKER_VIDEO_COMMAND_TEST") != "isolated" {
		t.Skip("isolated original video command runner required")
	}
	var reference struct {
		Decisions []struct {
			Policy ports.WorkerVideoPolicy
			Video  ports.WorkerVideoStream
			Audio  *ports.WorkerVideoAudio
			Format ports.WorkerVideoFormat
			Target ports.WorkerVideoTarget
			Error  string
			Remux  bool
		}
		Cases []struct {
			Name       string
			Policy     ports.WorkerVideoPolicy
			Target     ports.WorkerVideoTarget
			Video      ports.WorkerVideoStream
			Audio      *ports.WorkerVideoAudio
			Interfaces ports.WorkerVideoInterfaces
			Command    *ports.WorkerVideoCommand
			Error      string
		}
	}
	data, err := os.ReadFile("/tmp/worker-video-command-original.json")
	if err != nil {
		t.Fatal(err)
	}
	if err = json.Unmarshal(data, &reference); err != nil {
		t.Fatal(err)
	}
	for _, fixture := range reference.Cases {
		t.Run(fixture.Name, func(t *testing.T) {
			command, err := BuildWorkerVideoCommand(fixture.Policy, fixture.Interfaces, fixture.Target, fixture.Video, fixture.Audio)
			message := ""
			if err != nil {
				message = err.Error()
			}
			if message != fixture.Error {
				t.Fatalf("command error=%q want=%q", message, fixture.Error)
			}
			if fixture.Command != nil && !reflect.DeepEqual(command, *fixture.Command) {
				t.Fatalf("command differs:\n actual=%#v\nexpected=%#v", command, *fixture.Command)
			}
		})
	}
	for _, fixture := range reference.Decisions {
		target, err := WorkerVideoTranscodeTarget(fixture.Policy, fixture.Video, fixture.Audio)
		message := ""
		if err != nil {
			message = err.Error()
		}
		if target != fixture.Target || message != fixture.Error || WorkerVideoRemuxRequired(fixture.Policy, fixture.Format) != fixture.Remux {
			t.Fatalf("video decision differs: policy=%#v target=%q error=%q want=%q %q", fixture.Policy, target, message, fixture.Target, fixture.Error)
		}
	}
	t.Logf("original video commands matched: %d; no actual hardware encoding or business calls", len(reference.Cases))
	t.Logf("original transcode/remux decisions matched: %d", len(reference.Decisions))
}
