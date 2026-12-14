package settings

import (
	"net/url"
	"strings"
)

// ValidWatchURL 常用网站的网址核对,保存和检测用同一套:必须是带主机的 http 或 https。
func ValidWatchURL(raw string) bool {
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil {
		return false
	}
	return (u.Scheme == "http" || u.Scheme == "https") && u.Host != ""
}
