// Package migrate 从旧版面板迁移到本面板:子命令 migrate-legacy 只读地打开旧数据目录里的 SQLite 数据库
// (读取器是子包 sqlitefile,按 SQLite 官方文件格式文档自写),按结构认出旧数据,换算成新设置后经
// settings.Store.Update 写入;不改动旧安装。
//
// 命令契约(安装器 install.sh install --migrate-from 与容器测试依赖它):
//
//		wayfinder migrate-legacy [--data DIR] <旧数据目录或数据库文件> [--dry-run] [--force] [--report FILE]
//		wayfinder migrate-legacy [--data DIR] -- --from <旧数据目录或数据库文件> [--dry-run] [--force] [--report FILE]
//
//	  - cmd/wayfinder 先读取全局参数(--listen / --data / --run / --kernel-bin),遇到未登记的参数即报错,
//	    所以旧数据路径是第一个位置参数,子命令自己的参数写在它后面;
//	  - 标准输出的最后一行是 RESULT ok dryRun=<0|1> migrated=<n> skipped=<m> 或 RESULT fail <code>,
//	    code 取 model 的错误码,目标数据目录正被运行中的面板使用时为 busy;
//	  - 退出码 0 成功(含 --dry-run),1 失败(原因写到标准错误),2 用法错误;
//	  - 密码、密钥、会话与订阅链接里的令牌不出现在任何输出里,订阅链接只显示主机名。
//
// 旧数据的识别只看结构:目录第一层里开头是 SQLite 魔数的普通文件,其中有 key / value 两列的键值表,
// 键名里同时有 <前缀>subscriptions 与 <前缀>profile 的前缀即旧数据的命名空间;界面偏好在 config/ 下。
// 库文件旁边有非空的 -journal / -wal 文件时拒绝(旧面板仍在写)。
//
// 分流条目引用的规则集按面板默认来源核对(rulesets.txt,由 gen_rulesets.py 按主来源 SagerNet/sing-geoip 与
// SagerNet/sing-geosite 的 rule-set 分支、第二来源 MetaCubeX/meta-rules-dat 的 sing 分支的文件列表生成,随版本发布,
// 上游之后新增的规则集要等名单更新):
// 来源里有的照常迁移;geoip-private 在出口为直连时改由面板内置的私有地址直连代替(私有与保留地址在分流条目之前
// 就直连);其余来源里没有的从条目里去掉,记成「需要手动处理」的条目(Item.Manual,状态为 skipped,标准输出里以
// 「需要手动处理」开头),条目因此没有匹配条件时整条不迁移。下载不到的规则集不写进配置,迁移后条目会悄悄失效,
// 所以不能把它们报成已迁移。
//
// 测试里的样例数据由 testdata/gen_samples.py 生成,内容全部自编;测试不登记设置存储实现。
package migrate
