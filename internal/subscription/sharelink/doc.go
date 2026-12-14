// Package sharelink 订阅分享(并入设置里的「订阅管理」):把面板里的节点做成订阅链接,
// 给其他设备或代理软件取用,可选分享范围与过期时间。
//
// 订阅分享由本包实现,经 internal/subscription 的 packages.go 引入。internal/share 只管共享网络,不为
// EpShareLinks* / EpShareFetch 挂实现(重复登记会 panic)。
//
// 接口(init 里 apiregistry.Handle):
//   - EpShareLinksList / Create / Update / Delete(需登录):持久化在 settings.Document.ShareLinks,经
//     settings.Store.Update 写入;settings.SectionShareLinks 的默认值就是 NewDefault 给的空列表,本包不另登记。
//     id 由后端生成("l-" + 16 位随机十六进制);名字去掉首尾空白后不能为空、不能与其他分享重名(409);
//     新给的名字最多 64 个字符、不含控制字符(400),修改时沿用原名不再检查;
//     ExpireAt 可空,到了那一刻即算过期;Selection.All 为真时忽略其余,否则 SubscriptionIDs 与 NodeIDs
//     至少一项非空(id 去空白、去重后保存)。列表按创建时间排列。
//   - 视图 model.ShareLinkView:Path 为 /share/<令牌>,令牌只出现在这里;NodeCount 为按分享范围当前选中的
//     节点数(某种格式表示不了的节点写出时会被跳过,实际写出的条数可能更少);Expired;AccessCount /
//     LastAccessAt 见下文「统计」。
//   - EpShareFetch(站点根路径 GET /share/{token},免登录、令牌鉴权):令牌找不到、分享停用或已过期一律回
//     同样的 404,不区分是哪一种。HEAD 请求给同样的响应头。
//
// 令牌:32 字节 crypto/rand 随机数的 base64url(无填充,43 个字符)。新增时生成;修改时 RotateToken 为真才
// 换新,旧令牌随即失效。查找时长度不对直接不匹配,否则逐条比较 SHA-256 摘要(常量时间,不提前退出)。
// 令牌不进接口错误与日志:取用接口的错误照常交给统一错误输出,它对站点根接口在日志里记接口模板 /share/{token},
// 不记实际路径(apiregistry.LogPath);写出等环节 panic 时由本包接住,回 500「内部错误」,日志只记接口模板路径与
// 分享 id(不记 panic 原文,免得带出节点凭据);http.ErrAbortHandler 照原样再 panic。
//
// 内容:ports.NodeSource.Nodes → 按 Selection 选出(所列订阅的节点并上所列节点,按节点 id 去重,保持
// NodeSource 的顺序)→ format.FromOutbound 读回(读不回的节点跳过并记日志)→ format.WriteURIList /
// WriteClash(节点, 分享名) / WriteSingBox。分享内容只有节点,不含访问密码、内核密钥与订阅地址。
// NodeSource 未接线时取用、列表、新增与修改都回 503(不编造节点数,删除不受影响);写出失败回 500「内部错误」,
// 原文只进日志。
//
// 格式:?format= 取 uri / clash / singbox(model.ShareFormat,须完全一致),其他值回 400。没给时按 User-Agent
// (不分大小写)推定:含 clash / mihomo / stash / verge / flclash 的给 clash,否则含 sing-box / sfa / sfi /
// sfm / sft 的给 singbox,其余给 uri。成功响应的头(Cache-Control 错误响应也带;分享名按 RFC 8187 百分号编码):
//
//	Content-Type: text/plain; charset=utf-8(uri)、text/yaml; charset=utf-8(clash)、application/json(singbox)
//	Content-Disposition: attachment; filename*=UTF-8''<分享名>
//	profile-update-interval: 24
//	Cache-Control: no-store
//
// 节流:按连接的来源 IP(取 RemoteAddr,不看 X-Forwarded-For 等请求头;IPv4 映射的 IPv6 地址算作 IPv4),
// 用 golang.org/x/time/rate 的令牌桶:容量 30、每 2 秒补 1 次,长期平均每分钟至多 30 次。令牌对不对都先过节流,
// 超出回 429 并带 Retry-After(秒)。限速表在取用时顺带清理:距上次清理满一分钟就删掉空闲满一分钟的来源
// (此时桶已补满,不丢状态);表长上限 4096,满了以后的新来源共用一个桶,直到下次清理。
//
// 统计:AccessCount / LastAccessAt 不进设置文档,只记成功的 GET 取用。先记在内存,模块 "sharelink"
// (ports.OrderShare)启动时读入 <DataDir>/sharelinks/stats.json,每 30 秒检查一次、有变化才写(目录 0700、
// 文件 0600、先写临时文件再改名),Stop 时再写一次。删除分享时一并删掉它的统计,随下一次写入从文件里消失。
// 文件读不了或内容坏了只记警告,从零开始计数,不影响面板启动。
//
// 测试:format 的读回与写出放在包内函数变量后面,单测注入假实现;端到端用例(e2e_test.go)换回真实现,
// 读回或写出出错即失败。单测用 httptest.NewRecorder 经 httpserver.New 走完整路由,不占端口。
package sharelink
