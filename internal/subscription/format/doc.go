// Package format 识别订阅内容的格式,把其中的节点读成上游内核的 option 类型,
// 并把节点写回分享与内核所需的形态。本包只做内容与结构的换算:不联网、不读写文件、不碰设置存储。
//
// 各包职责:
//   - 本包:识别与读取(Read、FromOutbound)、写出(Outbound、ShareURI、WriteURIList、WriteClash、WriteSingBox)、
//     选项登记表(Context,registry.go);
//   - 上层 internal/subscription:拉取、合并、命名、定时刷新、接口与 ports.NodeSource,用 Read 与 Outbound / ShareURI;
//   - internal/subscription/sharelink:订阅分享,用 FromOutbound 与 Write*;
//   - internal/outbound:节点组与内核配置分段,用 Context 把 ports.NodeDefinition.Outbound 读回 option.Outbound。
//
// 支持的输入(Read 自动判断,内容可带 UTF-8 BOM、CRLF 换行):
//   - 节点链接列表:每行一条,整段可以 base64 编码(标准或 URL 安全字母表,可无填充);
//     ss / vmess / vless / trojan / hysteria / hysteria2(hy2)/ tuic / anytls / wireguard(wg)/
//     socks(socks5)/ http(https)/ ssh 等链接;
//   - Clash / Mihomo YAML:顶层 proxies 列表(其余键忽略);
//   - 内核 JSON:顶层 outbounds / endpoints 列表(direct、block、selector、urltest 等非节点类型跳过);
//   - SIP008 JSON:顶层 servers 列表。
//
// 约定:
//   - Entry.Options 一律是上游 option 包里对应类型的指针,字段由编译器校验;不支持的协议或参数
//     (如 ssr、snell、内核没有的传输方式)作为 Item.Reason 报告,不丢弃整段内容;
//   - 错误与 Reason 里不出现密码、密钥、UUID 与订阅地址;
//   - Read 的错误与 Reason 一样是给用户看的原因,不带包名前缀;其余函数(FromOutbound、Outbound、
//     Write*)的错误只进日志,带「format: 」前缀;
//   - 读取结果与写出内容逐字节确定:同样的输入得到同样的输出。
//
// 读取规则:
//   - 链接列表里空行、以 # 或 // 开头的注释行、"STATUS=…" 这类说明行(大写键加 '=')跳过;
//     不是 "协议://" 开头的行记为不能用的条目;整段没有一行是节点链接时报错;
//   - http:// 与 https:// 只有带用户名密码或 #名字、且没有路径(或路径只是 /)时才算节点,
//     其余是普通网址;https 节点启用 TLS;
//   - 节点名为空时生成「<协议> <服务器>:<端口>」;名字两端空白去掉;
//   - Clash 里显式写了 udp: false 的节点只走 TCP(network 为 tcp);没写时按内核缺省;
//   - 内核 JSON 里的拨号选项(绑定网卡、路由标记、DNS 查询设置等)只属于原设备,读入时清空;
//     依赖其他出站(detour)或引用本机证书 / 密钥文件的节点记为不能用;单独的 shadowtls 出站
//     只能给其他节点当前置、不能独立转发流量,也记为不能用;
//   - Shadowsocks 插件只支持 obfs-local(simple-obfs)与 v2ray-plugin,参数规范成固定写法;
//   - 每个可用节点都过一遍内核加载时会拒绝的取值检查(加密方式、密钥长度、TLS 必需、uTLS 指纹名、
//     Reality 公钥等),避免一个坏节点让整份内核配置加载失败。
//
// 写出规则:
//   - ShareURI 写不了的参数(多路复用、QUIC 窗口等调优项)不写;链接表示不了的节点
//     (未知插件、多个 WireGuard 对端、只有私钥的 SSH 等)返回 false;
//   - WriteClash / WriteSingBox 里名字重复的后来者加后缀「 2」「 3」…;Clash 节点名另避开组名与
//     DIRECT、REJECT 等内置名;没有可写节点时组里放 DIRECT,保证配置能加载;
//   - Clash 组名由调用方给的名字得出,不因名字写出失败:英文逗号(规则的字段分隔符)换成全角逗号,
//     换行等控制字符换成空格,去掉两端空白后为空时用「节点选择」,与内置名相同时加后缀「 2」。
package format
