// Package buildinfo 面板的版本与构建信息,由构建脚本经 -ldflags -X 写入。
package buildinfo

import (
	"runtime"
	"runtime/debug"
	"time"

	"wayfinder/internal/model"
)

// 由 -ldflags "-X wayfinder/internal/buildinfo.Version=… -X ….Commit=… -X ….BuildTime=…" 写入。
var (
	Version   = "dev"
	Commit    = ""
	BuildTime = ""
)

var startedAt = time.Now().UTC()

// StartedAt 面板进程启动时间。
func StartedAt() time.Time { return startedAt }

// Meta 返回构建信息;没写入 Commit 时取 Go 构建信息里的 vcs.revision。
func Meta() model.PanelMeta {
	commit := Commit
	if commit == "" {
		if bi, ok := debug.ReadBuildInfo(); ok {
			for _, s := range bi.Settings {
				if s.Key == "vcs.revision" {
					commit = s.Value
				}
			}
		}
	}
	return model.PanelMeta{
		Version:   Version,
		Commit:    commit,
		BuildTime: BuildTime,
		GoVersion: runtime.Version(),
		StartedAt: startedAt,
	}
}
