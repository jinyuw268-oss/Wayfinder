package model

import "time"

// SharedServerType 共享网络的服务类型(路由器上开给其他设备连入的代理服务)。
type SharedServerType string

const (
	SharedShadowsocks SharedServerType = "shadowsocks"
	SharedSOCKS       SharedServerType = "socks"
	SharedHTTP        SharedServerType = "http"
	SharedMixed       SharedServerType = "mixed"
)

// EnumValues 供前端类型生成。
func (SharedServerType) EnumValues() []string {
	return []string{string(SharedShadowsocks), string(SharedSOCKS), string(SharedHTTP), string(SharedMixed)}
}

// ServerUser 共享网络服务的用户。
type ServerUser struct {
	Name     string `json:"name"`
	Password string `json:"password" wf:"secret"`
}

// SharedServer 共享网络:一个对外提供的代理服务,连入的流量按分流或指定出口走。
type SharedServer struct {
	ID      string           `json:"id"`
	Name    string           `json:"name"`
	Enabled bool             `json:"enabled"`
	Type    SharedServerType `json:"type"`
	// Listen 监听地址,如 "0.0.0.0"、"::" 或某个 LAN 地址。
	Listen string `json:"listen"`
	Port   int    `json:"port"`
	// Method shadowsocks 的加密方式。
	Method string       `json:"method,omitempty"`
	Users  []ServerUser `json:"users,omitempty"`
	// Exit 为空表示连入流量按分流规则走;否则全部经该出口。
	Exit *ExitRef `json:"exit,omitempty"`
}

// ShareFormat 订阅分享输出的格式,由取用方在链接上用 ?format= 选择。
type ShareFormat string

const (
	ShareURIList ShareFormat = "uri"     // base64 编码的节点链接列表
	ShareClash   ShareFormat = "clash"   // Clash / Mihomo YAML
	ShareSingBox ShareFormat = "singbox" // 内核 JSON 出站列表
)

// EnumValues 供前端类型生成。
func (ShareFormat) EnumValues() []string {
	return []string{string(ShareURIList), string(ShareClash), string(ShareSingBox)}
}

// ShareSelection 订阅分享包含的节点:All 为 true 时为全部节点,否则为所列订阅的节点并上所列节点。
type ShareSelection struct {
	All             bool     `json:"all"`
	SubscriptionIDs []string `json:"subscriptionIds,omitempty"`
	NodeIDs         []string `json:"nodeIds,omitempty"`
}

// ShareLink 订阅分享(持久化形态)。Token 是链接里的访问令牌,接口里只以 ShareLinkView.Path(/share/<令牌>)
// 出现;前端按当前访问地址拼成完整链接与二维码。
type ShareLink struct {
	ID        string         `json:"id"`
	Name      string         `json:"name"`
	Enabled   bool           `json:"enabled"`
	Selection ShareSelection `json:"selection"`
	// ExpireAt 过期时间;为空表示不过期。
	ExpireAt  *time.Time `json:"expireAt,omitempty"`
	Token     string     `json:"token" wf:"secret"`
	CreatedAt time.Time  `json:"createdAt"`
}

// ShareLinkInput 新增 / 修改订阅分享的请求体(令牌由后端生成;RotateToken 为 true 时换新令牌)。
type ShareLinkInput struct {
	Name      string         `json:"name"`
	Enabled   bool           `json:"enabled"`
	Selection ShareSelection `json:"selection"`
	// ExpireAt 过期时间;为空表示不过期。修改(PUT 整体替换)时不带 expireAt 即清除原来的过期时间,不是保留。
	ExpireAt    *time.Time `json:"expireAt,omitempty"`
	RotateToken bool       `json:"rotateToken,omitzero"`
}

// ShareLinkView 订阅分享的接口视图。
type ShareLinkView struct {
	ID        string         `json:"id"`
	Name      string         `json:"name"`
	Enabled   bool           `json:"enabled"`
	Selection ShareSelection `json:"selection"`
	ExpireAt  *time.Time     `json:"expireAt,omitempty"`
	CreatedAt time.Time      `json:"createdAt"`
	// Path 分享地址的路径部分(/share/<令牌>);前端按当前访问地址拼成完整链接与二维码。
	Path string `json:"path"`
	// NodeCount 当前会输出的节点数。
	NodeCount    int        `json:"nodeCount"`
	LastAccessAt *time.Time `json:"lastAccessAt,omitempty"`
	AccessCount  int        `json:"accessCount"`
	Expired      bool       `json:"expired"`
}
