package model

import (
	"encoding/json"
	"time"
)

// RawJSON 原样透传的 JSON 片段(前端类型为 unknown)。
type RawJSON = json.RawMessage

// Health 健康检查响应(免鉴权,不带版本与路径信息)。
type Health struct {
	OK bool `json:"ok"`
}

// PanelMeta 面板构建信息与运行时信息。
type PanelMeta struct {
	Version   string `json:"version"`
	Commit    string `json:"commit,omitempty"`
	BuildTime string `json:"buildTime,omitempty"`
	GoVersion string `json:"goVersion"`
	// StartedAt 面板进程启动时间。
	StartedAt time.Time `json:"startedAt"`
	// TimeZone 面板实际生效的时区(IANA 名,如 "Asia/Shanghai"、"UTC"):面板设置里的时区;留空(跟随系统)或本机没有
	// 该时区数据时为路由器的系统时区。订阅与规则集每天定点更新按它计算,界面上的时间也按它显示。系统时区没有名字时
	// 为空,界面这时按浏览器所在设备的时区显示。
	TimeZone string `json:"timeZone,omitempty"`
}

// AuthState 鉴权状态(免鉴权接口):前端据此决定进入设置密码页、登录页还是主界面。
type AuthState struct {
	PasswordSet   bool `json:"passwordSet"`
	Authenticated bool `json:"authenticated"`
	// LockedUntil 登录失败过多被锁定时的解锁时间。
	LockedUntil *time.Time `json:"lockedUntil,omitempty"`
}

// PasswordSetup 首次设置访问密码。
type PasswordSetup struct {
	Password string `json:"password"`
}

// LoginRequest 登录。
type LoginRequest struct {
	Password string `json:"password"`
}

// PasswordChange 修改访问密码。
type PasswordChange struct {
	CurrentPassword string `json:"currentPassword"`
	NewPassword     string `json:"newPassword"`
}

// BackupScope 备份里按勾选包含的部分。节点组、目标分流、DNS、透明代理、测速设置、内核设置(管理接口密钥置空)
// 与面板设置总是包含;鉴权数据永不包含。
type BackupScope struct {
	// Subscriptions 订阅,连同依附于订阅的订阅分享。
	Subscriptions bool `json:"subscriptions"`
	Chains        bool `json:"chains"`
	Terminals     bool `json:"terminals"`
	SharedServers bool `json:"sharedServers"`
}

// BackupExportRequest 导出备份。
type BackupExportRequest struct {
	Include BackupScope `json:"include"`
}

// BackupFile 备份文件内容。Settings 为 settings.Document 去掉鉴权信息后的 JSON。
type BackupFile struct {
	Format    string      `json:"format"`
	Version   int         `json:"version"`
	CreatedAt time.Time   `json:"createdAt"`
	Include   BackupScope `json:"include"`
	Settings  RawJSON     `json:"settings"`
}

// ImportMode 恢复备份的方式。
type ImportMode string

const (
	ImportReplace ImportMode = "replace" // 替换:备份里包含的部分整体覆盖现有设置
	ImportAppend  ImportMode = "append"  // 追加:列表类对象追加,重名的跳过
)

// EnumValues 供前端类型生成。
func (ImportMode) EnumValues() []string {
	return []string{string(ImportReplace), string(ImportAppend)}
}

// BackupImportRequest 恢复备份。
type BackupImportRequest struct {
	Mode ImportMode `json:"mode"`
	File BackupFile `json:"file"`
}

// BackupImportResult 恢复结果:各部分导入 / 跳过的条数。
type BackupImportResult struct {
	Imported map[string]int `json:"imported"`
	Skipped  map[string]int `json:"skipped,omitempty"`
	Apply    *ApplyResult   `json:"apply,omitempty"`
}

// DiagnosticsBundle 诊断信息导出(已去掉密码、密钥、节点与订阅地址)。
type DiagnosticsBundle struct {
	GeneratedAt time.Time    `json:"generatedAt"`
	Panel       PanelMeta    `json:"panel"`
	Kernel      KernelStatus `json:"kernel"`
	// Settings 去敏后的设置。
	Settings RawJSON `json:"settings"`
	// KernelConfig 去敏后的内核配置。
	KernelConfig RawJSON    `json:"kernelConfig,omitempty"`
	Logs         []LogEntry `json:"logs,omitempty"`
	// System 系统信息键值(OpenWrt 版本、内核版本、内存、磁盘等)。
	System map[string]string `json:"system,omitempty"`
}

// EventType 事件流里的事件类型。
type EventType string

const (
	EventKernelState         EventType = "kernel.state"           // data: KernelStatus
	EventApplyDone           EventType = "apply.done"             // data: ApplyResult
	EventSubscriptionUpdated EventType = "subscription.refreshed" // data: RefreshResult
	EventProbeDone           EventType = "probe.done"             // data: ProbeAccepted(本轮完成的对象)
	EventFailoverSwitched    EventType = "failover.switched"      // data: GroupView
	EventSettingsChanged     EventType = "settings.changed"       // data: SettingsChange
	EventTransparentDegraded EventType = "tproxy.degraded"        // data: TransparentProxyStatus
)

// EnumValues 供前端类型生成。
func (EventType) EnumValues() []string {
	return []string{
		string(EventKernelState), string(EventApplyDone), string(EventSubscriptionUpdated),
		string(EventProbeDone), string(EventFailoverSwitched), string(EventSettingsChanged),
		string(EventTransparentDegraded),
	}
}

// Event 事件。前端收到后按类型刷新对应数据,不必轮询。
type Event struct {
	Type EventType `json:"type"`
	At   time.Time `json:"at"`
	Data any       `json:"data,omitempty"`
}

// SettingsChange 设置变更通知:哪些部分变了。
type SettingsChange struct {
	Revision int64 `json:"revision"`
	// Sections 变了的部分,取值为 settings.Section(前端类型 SettingsSection);鉴权数据(auth)的变化不发通知,不会出现。
	Sections []string `json:"sections"`
}

// StreamMessageType 实时流消息类型。
type StreamMessageType string

const (
	StreamData  StreamMessageType = "data"
	StreamError StreamMessageType = "error"
)

// EnumValues 供前端类型生成。
func (StreamMessageType) EnumValues() []string {
	return []string{string(StreamData), string(StreamError)}
}

// StreamMessage WebSocket 实时流的每条消息:type 为 data 时 data 是该流的数据类型,
// 为 error 时 error 给出原因(数据源不可达等),连接保持,数据源恢复后继续发 data。
type StreamMessage struct {
	Type  StreamMessageType `json:"type"`
	Data  any               `json:"data,omitempty"`
	Error *Error            `json:"error,omitempty"`
}
