package storage

import (
	"context"
	"github.com/mental1104/immich/server/internal/ports"
	"os"
)

// WorkerVideoDevices 读取原AppBootstrap能力，不轮询、不加载驱动、不借用生产服务连接。
type WorkerVideoDevices struct{}

// ProbeWorkerVideoInterfaces 在ctx下读取原固定三处位置，普通缺失沿原逻辑返回空能力；取消传播。
func (WorkerVideoDevices) ProbeWorkerVideoInterfaces(ctx context.Context) (ports.WorkerVideoInterfaces, error) {
	if err := ctx.Err(); err != nil {
		return ports.WorkerVideoInterfaces{}, err
	}
	result := ports.WorkerVideoInterfaces{DRI: []string{}}
	if entries, err := os.ReadDir("/dev/dri"); err == nil {
		for _, entry := range entries {
			result.DRI = append(result.DRI, entry.Name())
		}
	}
	icd, icdErr := os.Stat("/etc/OpenCL/vendors/mali.icd")
	device, deviceErr := os.Stat("/dev/mali0")
	result.Mali = icdErr == nil && deviceErr == nil && icd.Mode().IsRegular() && device.Mode()&os.ModeCharDevice != 0
	return result, ctx.Err()
}

var _ ports.WorkerVideoProbe = WorkerVideoDevices{}
