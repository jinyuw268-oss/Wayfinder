// Package deps 只做一件事:把依赖集里供各功能包直接 import 的包登记进 go.mod / go.sum,
// 让功能包 import 它们时不需要改 go.mod(go mod tidy 也不会把它们删掉)。本包不被任何代码引用。
//
// 依赖集(各项许可见 PROVENANCE.md):
//   - github.com/sagernet/sing-box、github.com/sagernet/sing:内核配置的 option 类型与按类型编码、规则集读写;
//   - github.com/coder/websocket:WebSocket 服务端(面板实时流)与客户端(内核管理接口实时流);
//   - go.yaml.in/yaml/v3:订阅里的 YAML 配置;
//   - github.com/miekg/dns:DNS 报文(诊断、直连应答);
//   - golang.org/x/crypto:访问密码哈希;golang.org/x/net:域名规范化与公共后缀;
//   - golang.org/x/sync、golang.org/x/time:并发额度、合并请求、限速;golang.org/x/sys:Linux 系统调用;
//   - github.com/google/go-cmp:测试里比较结构与配置。
//
// 契约文件:改动需同步 contracts.lock。新增依赖先在这里登记,并在来源清单里补齐许可。
package deps

import (
	_ "github.com/coder/websocket"
	_ "github.com/coder/websocket/wsjson"
	_ "github.com/google/go-cmp/cmp"
	_ "github.com/miekg/dns"
	_ "github.com/sagernet/sing-box/common/srs"
	_ "github.com/sagernet/sing-box/constant"
	_ "github.com/sagernet/sing-box/option"
	_ "github.com/sagernet/sing/common/json"
	_ "github.com/sagernet/sing/common/json/badoption"
	_ "go.yaml.in/yaml/v3"
	_ "golang.org/x/crypto/argon2"
	_ "golang.org/x/crypto/bcrypt"
	_ "golang.org/x/net/idna"
	_ "golang.org/x/net/publicsuffix"
	_ "golang.org/x/sync/errgroup"
	_ "golang.org/x/sync/semaphore"
	_ "golang.org/x/sync/singleflight"
	_ "golang.org/x/time/rate"
)
