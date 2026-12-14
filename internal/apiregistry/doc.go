// Package apiregistry 是面板 REST / WebSocket 接口的登记处:
//
//   - 接口清单(endpoints.go):全部接口的 id、方法、路径、鉴权要求与请求 / 响应类型;
//     前端类型与调用函数由 tools/apigen 从这份清单生成;
//   - 登记:功能包在自己文件的 init() 里用 Handle / HandleStream 按 id 挂上实现;未知 id、重复登记、
//     REST 与流的种类不符都会 panic;
//   - httpserver 只遍历清单装配路由,没挂实现的接口统一回 501 not_implemented(detail 里写接口 id);
//   - 统一错误封装(WriteError)、JSON 读写(DecodeJSON / WriteJSON)、鉴权中间件接口(Authenticator)。
//
// 新增接口时在清单里加一项、在功能包里挂实现,再重新生成前端类型(go run ./tools/apigen);main、httpserver
// 不用改。
//
// 契约文件:改动需同步 contracts.lock(go run ./tools/repocheck -update-lock)。
package apiregistry
