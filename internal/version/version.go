// Package version 提供构建时注入的版本信息。
package version

import (
	"fmt"
	"runtime"
)

var (
	Version   = "dev"
	Commit    = "none"
	BuildTime = "unknown"
)

// Info 是 --version 的结构化输出。
type Info struct {
	Name      string `json:"name"`
	Version   string `json:"version"`
	Commit    string `json:"commit"`
	BuildTime string `json:"build_time"`
	Go        string `json:"go"`
}

// Get 返回当前进程的版本信息。
func Get(name string) Info {
	return Info{
		Name:      name,
		Version:   Version,
		Commit:    Commit,
		BuildTime: BuildTime,
		Go:        runtime.Version(),
	}
}

// String 返回单行版本描述。
func String(name string) string {
	return fmt.Sprintf("%s %s (commit %s, built %s, %s)",
		name, Version, Commit, BuildTime, runtime.Version())
}
