package config

import "testing"

// TestLoadIOSHLSFlag 保留原开关的字面 true 语义，避免配置遗漏导致正式播放器收到 MOV 原片。
func TestLoadIOSHLSFlag(t *testing.T) {
	t.Setenv("DB_PASSWORD", "synthetic1970")
	for _, value := range []string{"", "false", "1", "TRUE", "true"} {
		t.Run(value, func(t *testing.T) {
			t.Setenv("IMMICH_EXPERIMENTAL_IOS_HLS", value)
			cfg, err := Load()
			if err != nil {
				t.Fatal("Synthetic configuration failed")
			}
			if cfg.ExperimentalHLS != (value == "true") {
				t.Fatal("HLS flag differs from original literal true contract")
			}
		})
	}
}
