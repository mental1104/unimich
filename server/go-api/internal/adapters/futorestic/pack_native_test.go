//go:build restic_runtime

package futorestic

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"

	"github.com/mental1104/immich/server/go-api/internal/adapters/futoconnections"
	"github.com/mental1104/immich/server/go-api/internal/domain"
)

// TestNativePackSizeDiscoveryBackupPrune 使用真实发现HTTP和冻结Restic，检查4MiB配置影响真实pack并保留恢复字节。
// 本专项必须提供工具路径；只操作t.TempDir合成仓库，不属于主API HTTP门禁或性能基准。
func TestNativePackSizeDiscoveryBackupPrune(t *testing.T) {
	tool := os.Getenv("UNIMICH_RESTIC_BINARY")
	if tool == "" {
		t.Fatal("UNIMICH_RESTIC_BINARY is required")
	}
	var server *httptest.Server
	server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/pointer" {
			fmt.Fprintf(w, `{"meta_url":%q}`, server.URL+"/meta")
			return
		}
		_, _ = w.Write([]byte(`{"api_root":"https://synthetic.invalid/api","config":{"restic_pack_size_mib":4},"default_site":"site","sites":[{"code":"site","display_name":"Site","description":"","rest_url":"https://synthetic.invalid","default_cluster":"cluster","site_config":{},"clusters":[{"code":"cluster","display_name":"Cluster","cluster_config":{}}]}]}`))
	}))
	defer server.Close()
	root := t.TempDir()
	source := filepath.Join(root, "synthetic1970.bin")
	data := make([]byte, 32*1024*1024)
	if _, err := rand.Read(data); err != nil {
		t.Fatal(err)
	}
	expected := sha256.Sum256(data)
	if err := os.WriteFile(source, data, 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.Chtimes(source, time.Unix(86400, 0), time.Unix(86400, 0)); err != nil {
		t.Fatal(err)
	}
	endpoint := filepath.Join(root, "repository")
	client := New(tool, filepath.Join(root, "cache"), environmentConfig{}, futoconnections.New(server.URL+"/pointer"))
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	const password = "synthetic-native-pack1970"
	if err := client.Init(ctx, endpoint, password, domain.FutoPlacement{}); err != nil {
		t.Fatal(err)
	}
	parameters := domain.FutoResticParameters{Endpoint: endpoint, Password: password}
	if _, err := client.RunFutoRestic(ctx, parameters, []string{"backup", source}, nil); err != nil {
		t.Fatal(err)
	}
	largePacks := 0
	var largest int64
	if err := filepath.WalkDir(filepath.Join(endpoint, "data"), func(path string, entry os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if entry.IsDir() {
			return nil
		}
		info, err := entry.Info()
		if err != nil {
			return err
		}
		if info.Size() > 1024*1024 {
			largePacks++
		}
		if info.Size() > largest {
			largest = info.Size()
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	if largePacks < 4 {
		t.Fatalf("configured pack size did not affect actual artifacts: large-packs=%d", largePacks)
	}
	if _, err := client.RunFutoRestic(ctx, parameters, []string{"prune"}, nil); err != nil {
		t.Fatal(err)
	}
	target := filepath.Join(root, "restored")
	// 独立直接调用冻结工具恢复，不复用待测命令适配器构造恢复参数。
	command := exec.CommandContext(ctx, tool, "restore", "latest", "--target", target, "--no-cache", "--json")
	command.Env = []string{"PATH=" + os.Getenv("PATH"), "HOME=" + os.Getenv("HOME"), "RESTIC_PASSWORD=" + password, "RESTIC_REPOSITORY=" + endpoint}
	if err := command.Run(); err != nil {
		t.Fatal("independent restore failed")
	}
	restored, err := os.ReadFile(filepath.Join(target, source))
	if err != nil {
		t.Fatal(err)
	}
	if sha256.Sum256(restored) != expected {
		t.Fatal("prune changed restored bytes")
	}
	proof, _ := json.Marshal(map[string]any{"configuredPackMiB": 4, "syntheticBytes": len(data), "largePacks": largePacks, "largestPackBytes": largest, "independentRestoreHashMatches": true})
	t.Log(string(proof))
}
