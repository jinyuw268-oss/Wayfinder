// Package web 内嵌前端构建产物。npm --prefix web run build 输出到 web/dist/app,
// go build 时经 embed 打进面板二进制;没构建过时 Assets 返回 ok=false,面板仍能启动并提示。
//
// 契约文件:改动需同步 contracts.lock。
package web

import (
	"embed"
	"io/fs"
)

//go:embed all:dist
var dist embed.FS

// Assets 返回前端产物(根下有 index.html);尚未构建时 ok 为 false。
func Assets() (fsys fs.FS, ok bool) {
	sub, err := fs.Sub(dist, "dist/app")
	if err != nil {
		return nil, false
	}
	if _, err := fs.Stat(sub, "index.html"); err != nil {
		return nil, false
	}
	return sub, true
}
