package model

import "time"

// SubscriptionSource 订阅来源。
type SubscriptionSource string

const (
	SourceRemote SubscriptionSource = "remote" // 订阅链接(一行一个,可含内网 / 本机地址)
	SourceInline SubscriptionSource = "inline" // 手动节点或本地导入的内容(节点链接或配置文本)
)

// EnumValues 供前端类型生成。
func (SubscriptionSource) EnumValues() []string {
	return []string{string(SourceRemote), string(SourceInline)}
}

// UpdateMode 自动更新方式。
type UpdateMode string

const (
	UpdateDaily    UpdateMode = "daily"    // 每天在 At 时刻
	UpdateInterval UpdateMode = "interval" // 每 IntervalMin 分钟
)

// EnumValues 供前端类型生成。
func (UpdateMode) EnumValues() []string {
	return []string{string(UpdateDaily), string(UpdateInterval)}
}

// AutoUpdate 定时自动更新设置(订阅、规则集共用)。
type AutoUpdate struct {
	Enabled bool       `json:"enabled"`
	Mode    UpdateMode `json:"mode"`
	// At 每天更新的本地时刻 "HH:MM"(按面板时区)。
	At          string `json:"at,omitempty"`
	IntervalMin int    `json:"intervalMin,omitzero"`
}

// Subscription 订阅配置(持久化形态)。URLs 与 Inline 属于敏感内容,接口只回 SubscriptionView。
type Subscription struct {
	ID      string             `json:"id"`
	Name    string             `json:"name"`
	Source  SubscriptionSource `json:"source"`
	URLs    []string           `json:"urls,omitempty" wf:"secret"`
	Inline  string             `json:"inline,omitempty" wf:"secret"`
	Enabled bool               `json:"enabled"`
	// AutoUpdate 只对 remote 有效。
	AutoUpdate AutoUpdate `json:"autoUpdate"`
	// NamePrefix 节点显示名前加订阅名前缀。
	NamePrefix bool `json:"namePrefix"`
	// NodeDNS 只用于查询本订阅节点服务器域名的专用 DNS(见 settings.DNS.NodeServers)。
	NodeDNS bool `json:"nodeDns"`
	// VerifyTLS 拉取订阅时是否校验 HTTPS 证书,默认不校验。
	VerifyTLS bool `json:"verifyTls"`
	// RecognizeRate 从节点名识别倍率。false 时该订阅的节点一律未标明;手动节点不受此开关管。
	RecognizeRate bool   `json:"recognizeRate"`
	UserAgent     string `json:"userAgent,omitempty"`
	// Include / Exclude 按节点原始名筛选的正则(RE2),为空不筛。
	Include string `json:"include,omitempty"`
	Exclude string `json:"exclude,omitempty"`
	// DisabledNodes 用户停用的节点(原始名)。
	DisabledNodes []string `json:"disabledNodes,omitempty"`
}

// SubscriptionInput 新增 / 修改订阅的请求体。URLs、Inline 为 null(或缺省)表示保留原值。
type SubscriptionInput struct {
	Name       string             `json:"name"`
	Source     SubscriptionSource `json:"source"`
	URLs       *[]string          `json:"urls,omitempty"`
	Inline     *string            `json:"inline,omitempty"`
	Enabled    bool               `json:"enabled"`
	AutoUpdate AutoUpdate         `json:"autoUpdate"`
	NamePrefix bool               `json:"namePrefix"`
	NodeDNS    bool               `json:"nodeDns"`
	VerifyTLS  bool               `json:"verifyTls"`
	// RecognizeRate 省略时,新增默认开启,修改保持原值。
	RecognizeRate *bool    `json:"recognizeRate,omitempty"`
	UserAgent     string   `json:"userAgent,omitempty"`
	Include       string   `json:"include,omitempty"`
	Exclude       string   `json:"exclude,omitempty"`
	DisabledNodes []string `json:"disabledNodes,omitempty"`
}

// SubscriptionImport 本地导入:把一段内容(节点链接、订阅文本或配置文件内容)存成内联订阅。
type SubscriptionImport struct {
	Name    string `json:"name"`
	Content string `json:"content"`
}

// SubscriptionTraffic 订阅提供方给出的流量与到期信息。
type SubscriptionTraffic struct {
	UploadBytes   int64      `json:"uploadBytes"`
	DownloadBytes int64      `json:"downloadBytes"`
	TotalBytes    int64      `json:"totalBytes"`
	ExpireAt      *time.Time `json:"expireAt,omitempty"`
}

// SubscriptionStatus 订阅的运行状态。
type SubscriptionStatus struct {
	NodeCount    int        `json:"nodeCount"`
	UpdatedAt    *time.Time `json:"updatedAt,omitempty"`
	NextUpdateAt *time.Time `json:"nextUpdateAt,omitempty"`
	Updating     bool       `json:"updating"`
	// LastError 最近一次刷新失败的原因(已去掉地址与密钥)。
	LastError string `json:"lastError,omitempty"`
	// FailCount 连续刷新失败的次数,成功后清零。0 省略。次数记在订阅缓存里,组装视图时写入。
	FailCount int                  `json:"failCount,omitzero"`
	Traffic   *SubscriptionTraffic `json:"traffic,omitempty"`
	// UsageMissing 最近一次成功刷新的响应没有给出上传与下载两项用量,这时 Traffic 里的两项不代表实际用量。
	UsageMissing bool `json:"usageMissing,omitempty"`
}

// SubscriptionView 订阅的接口视图:不含订阅地址与内联内容。
type SubscriptionView struct {
	ID            string             `json:"id"`
	Name          string             `json:"name"`
	Source        SubscriptionSource `json:"source"`
	Enabled       bool               `json:"enabled"`
	AutoUpdate    AutoUpdate         `json:"autoUpdate"`
	NamePrefix    bool               `json:"namePrefix"`
	NodeDNS       bool               `json:"nodeDns"`
	VerifyTLS     bool               `json:"verifyTls"`
	RecognizeRate bool               `json:"recognizeRate"`
	UserAgent     string             `json:"userAgent,omitempty"`
	Include       string             `json:"include,omitempty"`
	Exclude       string             `json:"exclude,omitempty"`
	// DisabledNodes 用户停用的节点(原始名)。
	DisabledNodes []string `json:"disabledNodes,omitempty"`
	// URLHosts 订阅链接的主机名提示(如 "sub.example.com"),只供识别,不含路径与参数。
	URLHosts []string `json:"urlHosts,omitempty"`
	// URLCount 订阅链接条数。
	URLCount int                `json:"urlCount"`
	Status   SubscriptionStatus `json:"status"`
}

// RefreshResult 一次订阅刷新的结果。
type RefreshResult struct {
	SubscriptionID string `json:"subscriptionId"`
	OK             bool   `json:"ok"`
	NodeCount      int    `json:"nodeCount"`
	Added          int    `json:"added"`
	Removed        int    `json:"removed"`
	// Failed 识别失败、被丢弃的条目数。
	Failed int `json:"failed"`
	// Errors 失败原因摘要(已去掉地址与密钥)。
	Errors []string  `json:"errors,omitempty"`
	At     time.Time `json:"at"`
}
