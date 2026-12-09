//go:build wasip1

// 本文件只编译为隔离差分的外部 WASI 插件，不进入服务端运行包。
package main

import (
	"encoding/json"
	"github.com/extism/go-pdk"
)

// 宿主导入沿原 Extism SDK ABI；实际业务仍由两端生产宿主适配执行。
//
//go:wasmimport extism:host/user searchAlbums
func searchAlbums(uint64) uint64

//go:wasmimport extism:host/user createAlbum
func createAlbum(uint64) uint64

//go:wasmimport extism:host/user addAssetsToAlbum
func addAssetsToAlbum(uint64) uint64

//go:wasmimport extism:host/user addAssetsToAlbums
func addAssetsToAlbums(uint64) uint64

//go:wasmimport extism:host/user bulkTagAssets
func bulkTagAssets(uint64) uint64

//go:wasmimport extism:host/user httpRequest
func httpRequest(uint64) uint64

// fixture 直接输出配置指定的合法协议回复，或通过真实宿主调用把信封回传给本轮 HTTP 接收器。
//
//go:wasmexport fixture
func fixture() int32 {
	var value struct {
		Config struct {
			Reply     json.RawMessage `json:"reply"`
			Fail      bool            `json:"fail"`
			Host      string          `json:"host"`
			Args      json.RawMessage `json:"args"`
			Token     *string         `json:"token"`
			Zero      bool            `json:"zero"`
			ReportURL string          `json:"reportURL"`
		} `json:"config"`
		Workflow struct {
			Token string `json:"authToken"`
		} `json:"workflow"`
	}
	if err := pdk.InputJSON(&value); err != nil {
		pdk.SetError(err)
		return 1
	}
	if value.Config.Fail {
		pdk.SetErrorString("synthetic workflow plugin failure")
		return 1
	}
	if value.Config.Host != "" {
		token := value.Workflow.Token
		if value.Config.Token != nil {
			token = *value.Config.Token
		}
		memory, err := pdk.AllocateJSON(map[string]any{"authToken": token, "args": value.Config.Args})
		if err != nil {
			pdk.SetError(err)
			return 1
		}
		offset := uint64(memory.Offset())
		if value.Config.Zero {
			offset = 0
		}
		var response uint64
		switch value.Config.Host {
		case "searchAlbums":
			response = searchAlbums(offset)
		case "createAlbum":
			response = createAlbum(offset)
		case "addAssetsToAlbum":
			response = addAssetsToAlbum(offset)
		case "addAssetsToAlbums":
			response = addAssetsToAlbums(offset)
		case "bulkTagAssets":
			response = bulkTagAssets(offset)
		case "httpRequest":
			response = httpRequest(offset)
		}
		if value.Config.ReportURL != "" {
			var reply json.RawMessage
			if err = pdk.JSONFrom(response, &reply); err != nil {
				pdk.SetError(err)
				return 1
			}
			report, err := pdk.AllocateJSON(map[string]any{"authToken": value.Workflow.Token, "args": []any{value.Config.ReportURL, map[string]any{"method": "POST", "headers": map[string]string{"Content-Type": "application/json"}, "body": string(reply)}}})
			if err != nil {
				pdk.SetError(err)
				return 1
			}
			httpRequest(uint64(report.Offset()))
		}
	}
	if len(value.Config.Reply) == 0 {
		pdk.OutputString(`{}`)
	} else {
		pdk.Output(value.Config.Reply)
	}
	return 0
}

// main 留空以生成可重复调用的 WASI reactor；外部只调用 fixture 导出。
func main() {}
