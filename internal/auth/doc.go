// Package auth 访问密码与会话:首次设置、登录、退出、修改密码、登录节流与锁定,并实现鉴权中间件。
//
// 接口(见 apiregistry/endpoints.go):EpAuthState、EpAuthSetup、EpAuthLogin(免鉴权),
// EpAuthLogout、EpAuthChangePassword(需登录)。init() 里 apiregistry.SetAuthenticator 登记鉴权实现,
// httpserver 对每个受保护接口与实时流握手调用它;写请求的客户端标识头由 httpserver 在前面检查。
//
// 密码:argon2id(m=19456 KiB、t=2、p=1、盐 16 字节、输出 32 字节),以带参数的 PHC 字符串存进
// settings.Auth.PasswordHash;参数调整后,登录成功时按新参数重算并保存。比较用常量时间,
// 同时进行的哈希计算最多 2 个。密码 8–128 个字符(按 rune 计),不能全是空白。
// 登录校验期间已存的哈希被改动(另一次登录按新参数重算、改密、外部重置)时,重新取缓存按最新的哈希再校验一次,
// 仍不对才按密码错计数;只再试一次,再变就回 503(访问密码刚刚被修改,请重试),不计数。
//
// 会话:Cookie wf_session(Path=/、HttpOnly、SameSite=Strict,TLS 请求加 Secure)里放无状态签名令牌
// (HMAC-SHA256,密钥 settings.Auth.SessionKey):版本、16 字节会话 id、登录时间、过期时间。
// 空闲有效期 7 天、绝对有效期 30 天;GET /auth/state 时剩余不足 6.5 天续签同一会话。
// 退出时作废会话 id,作废表在内存并持久化到 <DataDir>/auth-revoked.json;超过 1024 条改为轮换会话密钥。
// 修改密码、重置密码都轮换会话密钥,其他会话全部失效。令牌与 Cookie 值不写日志。
//
// 节流:只对真正的鉴权失败计数(登录密码错 401、修改密码时当前密码错 403)。按客户端计
// (IPv4 按地址、IPv6 按 /64,只看连接对端地址),5 分钟内 3 次失败锁定 5 分钟;全体 5 分钟内 20 次失败
// 全体锁定 5 分钟。锁定中回 too_many_requests + RetryDetail,锁定期间的请求不计数、不延长锁定。
// 访问密码在本模块之外被改动(reset-password、迁移导入等)时清空全部计数与锁定;面板里的首设、改密与
// 登录时按新参数重算哈希不清空,免得改一次密码就解除了别人的锁定。
//
// 模块 "auth"(ports.OrderAuth):经 settings.Store 读写鉴权数据并缓存,Subscribe 收到 auth 部分变化
// (含其他进程改写数据文件,设置模块约 2 秒内发现)时刷新;定时清理过期的作废条目与节流条目。
// 免鉴权的 state / setup / login 先让存储检查数据文件有没有被其他进程改写,命令行刚重置的密码马上生效;
// 受保护接口的鉴权只用缓存。
// 子命令 reset-password [--data DIR] [-]:不带参数时清除访问密码;参数 - 表示从标准输入第一行读新密码并
// 直接设置(标准输入是终端时先提示,输入内容会显示在屏幕上)。两种都轮换会话密钥、删除作废表;
// 面板运行中也可以执行。数据目录里没有 settings.json 时(--data 写错、数据盘没挂上)报错退出,不新建数据。
//
// 测试资源:端口 2252–2255,网络命名空间前缀 wf-a-(本包用不到)。
package auth
