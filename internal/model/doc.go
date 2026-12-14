// Package model 定义面板各模块共用的领域类型:节点、节点组、订阅、目标分流条目、终端策略、
// 链式代理、共享网络、订阅分享、连接、内存样本、运行状态、事件与统一错误封装。
// 这些类型同时是 REST / WebSocket 接口的 JSON 形态,前端类型由 tools/apigen 从这里生成。
//
// 契约文件:改动后重新生成前端类型(go run ./tools/apigen),并同步 contracts.lock
// (go run ./tools/repocheck -update-lock)。
//
// JSON 约定:
//   - 字段名 camelCase;可选字段带 omitempty;
//   - 时间为 RFC 3339(UTC),零值不输出(用指针或 omitempty);
//   - 时长用毫秒整数,字段名以 Ms 结尾;秒级字段以 Sec 结尾;字节数以 Bytes 结尾;
//   - 引用其他对象一律用稳定的 id(MemberRef / ExitRef),显示名只用于展示和内核标签;
//   - 状态一律给语义值(如 NodeStatus),文案与颜色由前端映射,后端不下发展示文案。
package model
