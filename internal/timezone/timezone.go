package timezone

import (
	"context"
	"path/filepath"
	"strings"
	"time"

	"wayfinder/internal/ports"
	"wayfinder/internal/settings"
)

// localtimeFile 没有 TZ 环境变量时系统时区的来源。
const localtimeFile = "/etc/localtime"

// Current 按 ctx 里 Hub 登记的设置存储算出生效时区;设置读不到时为空。
func Current(ctx context.Context) string {
	st, err := ports.Use[settings.Store](ctx)
	if err != nil {
		return ""
	}
	doc, err := st.Load(ctx)
	if err != nil {
		return ""
	}
	return Effective(doc)
}

// Effective 生效时区的 IANA 名:面板设置里的时区;留空或本机没有该时区数据时为系统时区(见 System)。
func Effective(doc *settings.Document) string {
	if tz := strings.TrimSpace(doc.Panel.TimeZone); tz != "" {
		if _, err := time.LoadLocation(tz); err == nil {
			return tz
		}
	}
	return System()
}

// System 系统时区的 IANA 名;没有名字时为空(界面这时按浏览器所在设备的时区显示)。
func System() string { return systemName(time.Local.String(), localtimeFile) }

// systemName 按 time.Local 的名字推出 IANA 名:名字是 "Local"(读了 localtime 文件)时取该文件在 zoneinfo/ 之后的路径,
// TZ 写成时区数据文件的绝对路径时同样处理;推不出、或推出的名字本机没有时区数据时为空。
func systemName(local, localtime string) string {
	name := local
	if name == "Local" {
		target, err := filepath.EvalSymlinks(localtime)
		if err != nil {
			return ""
		}
		name = filepath.ToSlash(target)
	}
	if i := strings.LastIndex(name, "zoneinfo/"); i >= 0 {
		name = name[i+len("zoneinfo/"):]
	}
	if name == "" || name == "Local" {
		return ""
	}
	if _, err := time.LoadLocation(name); err != nil {
		return ""
	}
	return name
}
