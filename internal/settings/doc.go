// Package settings 定义面板持久化设置的输入模型(Document 及各部分)与存储接口(Store)。
//
// 契约文件:doc.go、document.go、store.go、defaults.go、redact.go 定义设置的结构与读写约定,改动需同步
// contracts.lock;存储实现写在本目录的其他文件里(例如 store_file.go),各功能包一律经 Store 接口读写,
// 不直接读写文件。
//
// 约定:
//   - 各功能包只改自己负责的部分(Section),在自己的接口处理里校验后经 Store.Update 写入;
//   - 默认值由负责该部分的功能包在自己包的 init() 里 RegisterDefaults 登记,NewDefault 汇总;
//   - 带 `wf:"secret"` 标签的字段是敏感值:接口响应、日志与诊断导出前用 Redact 抹去。
package settings
