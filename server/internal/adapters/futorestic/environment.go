package futorestic

import "os"

// resticEnvironment 保留原restic-wrapper的PATH/HOME白名单；不继承父进程AWS、数据库或动态加载配置。
// HOME仍允许原工具读取安装者已有的凭据文件；仓库/密码由具体命令单独添加，不接受同名父环境覆盖。
func resticEnvironment() []string {
	return []string{"PATH=" + os.Getenv("PATH"), "HOME=" + os.Getenv("HOME")}
}
