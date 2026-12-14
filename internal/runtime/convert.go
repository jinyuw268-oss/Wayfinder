package runtime

import (
	"bufio"
	"encoding/json"
	"os"
	"path/filepath"
	"regexp"
	goruntime "runtime"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"wayfinder/internal/model"
	"wayfinder/internal/ports"
)

// maxMessageRunes 一条日志正文的上限(按字符计),超出截断并以「…」结尾。
const maxMessageRunes = 4000

// kernelTraffic 内核 traffic 流的一条消息:最近一秒上传 / 下载的字节数。
type kernelTraffic struct {
	Up   *int64 `json:"up"`
	Down *int64 `json:"down"`
}

// decodeTraffic 读取一条 traffic 消息。
func decodeTraffic(raw json.RawMessage) (up, down int64, err error) {
	var m kernelTraffic
	if err := json.Unmarshal(raw, &m); err != nil || m.Up == nil || m.Down == nil {
		return 0, 0, badMessage("traffic")
	}
	return max(*m.Up, 0), max(*m.Down, 0), nil
}

// kernelMemory 内核 memory 流的一条消息;增强内核(memory_rss 能力)多带 rss。
type kernelMemory struct {
	Inuse   *int64 `json:"inuse"`
	OSLimit int64  `json:"oslimit"`
	RSS     int64  `json:"rss"`
}

// memorySample 换算一条 memory 消息。上游内核每条连接的第一条消息把 inuse 置 0 作为图表起点,
// 这样的消息不是真实读数,ok 为 false(不发出)。rss 缺失时经 procRSS 读进程常驻内存,仍拿不到就只给 inuse。
func memorySample(raw json.RawMessage, procRSS func() (int64, bool), at time.Time) (s model.MemSample, ok bool, err error) {
	var m kernelMemory
	if err := json.Unmarshal(raw, &m); err != nil || m.Inuse == nil {
		return model.MemSample{}, false, badMessage("memory")
	}
	if *m.Inuse <= 0 {
		return model.MemSample{}, false, nil
	}
	s = model.MemSample{InuseBytes: *m.Inuse, OSLimitBytes: max(m.OSLimit, 0), Source: model.MemInuse, At: at}
	switch {
	case m.RSS > 0:
		s.RSSBytes, s.Source = m.RSS, model.MemRSS
	case procRSS != nil:
		if rss, found := procRSS(); found {
			s.RSSBytes, s.Source = rss, model.MemRSS
		}
	}
	return s, true, nil
}

// defaultProcRoot 只有 Linux 读 /proc;其他系统返回空串,表示不读。
func defaultProcRoot() string {
	if goruntime.GOOS == "linux" {
		return "/proc"
	}
	return ""
}

// readProcRSS 读 <root>/<pid>/status 里的 VmRSS(kB 换算为字节)。root 为空、pid 不合法或读不到时 found 为 false。
func readProcRSS(root string, pid int) (rss int64, found bool) {
	if root == "" || pid <= 0 {
		return 0, false
	}
	f, err := os.Open(filepath.Join(root, strconv.Itoa(pid), "status"))
	if err != nil {
		return 0, false
	}
	defer f.Close()
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		rest, ok := strings.CutPrefix(sc.Text(), "VmRSS:")
		if !ok {
			continue
		}
		fields := strings.Fields(rest)
		if len(fields) != 2 || fields[1] != "kB" {
			return 0, false
		}
		kb, err := strconv.ParseInt(fields[0], 10, 64)
		if err != nil || kb <= 0 {
			return 0, false
		}
		return kb * 1024, true
	}
	return 0, false
}

// kernelLog 内核 logs 流的一条消息。
type kernelLog struct {
	Type    string `json:"type"`
	Payload string `json:"payload"`
}

// logEntry 换算一条 logs 消息;正文清理后为空时 ok 为 false。
func logEntry(raw json.RawMessage, at time.Time) (e model.LogEntry, ok bool, err error) {
	var m kernelLog
	if err := json.Unmarshal(raw, &m); err != nil {
		return model.LogEntry{}, false, badMessage("logs")
	}
	msg := cleanMessage(m.Payload)
	if msg == "" {
		return model.LogEntry{}, false, nil
	}
	return model.LogEntry{Time: at.UTC(), Level: kernelLevel(m.Type), Source: model.LogFromKernel, Message: msg}, true, nil
}

// kernelLevel 内核级别名换算为面板级别:warn → warning,trace → debug,fatal / panic → error,未知按 info。
func kernelLevel(s string) model.LogLevel {
	switch strings.ToLower(strings.TrimSpace(s)) {
	case "trace", "debug":
		return model.LogDebug
	case "warn", "warning":
		return model.LogWarning
	case "error", "fatal", "panic":
		return model.LogError
	default:
		return model.LogInfo
	}
}

// ansiRE 终端控制序列:CSI(颜色等)、OSC(以 BEL 或 ESC \ 结尾)与其余两字节转义。
var ansiRE = regexp.MustCompile(`\x1b\[[0-?]*[ -/]*[@-~]|\x1b\][^\x07\x1b]*(?:\x07|\x1b\\)|\x1b[@-Z\\-_]`)

// cleanMessage 去掉终端控制序列与首尾空白,超长截断。
func cleanMessage(s string) string {
	if strings.IndexByte(s, 0x1b) >= 0 {
		s = ansiRE.ReplaceAllString(s, "")
		s = strings.ReplaceAll(s, "\x1b", "")
	}
	s = strings.TrimSpace(s)
	if !utf8.ValidString(s) {
		s = strings.ToValidUTF8(s, "\uFFFD")
	}
	if utf8.RuneCountInString(s) <= maxMessageRunes {
		return s
	}
	cut, n := 0, 0
	for i := range s {
		if n == maxMessageRunes {
			cut = i
			break
		}
		n++
	}
	return strings.TrimRightFunc(s[:cut], func(r rune) bool { return r == ' ' || r == '\t' || r == '\n' || r == '\r' }) + "…"
}

// decodeConnections 读取一条 connections 流消息(与 /connections 快照同形,多出的 memory 字段不用)。
func decodeConnections(raw json.RawMessage) (ports.ClashConnections, error) {
	var c ports.ClashConnections
	if err := json.Unmarshal(raw, &c); err != nil {
		return ports.ClashConnections{}, badMessage("connections")
	}
	return c, nil
}

// connectionsSnapshot 内核连接表换算为接口类型。内核给出的顺序不稳定,按开始时间从新到旧、再按 id 排序。
func connectionsSnapshot(c ports.ClashConnections, at time.Time) model.ConnectionsSnapshot {
	out := model.ConnectionsSnapshot{
		UploadTotalBytes:   c.UploadTotal,
		DownloadTotalBytes: c.DownloadTotal,
		Connections:        make([]model.Connection, 0, len(c.Connections)),
		At:                 at,
	}
	for _, k := range c.Connections {
		conn := model.Connection{
			ID:              k.ID,
			Network:         k.Metadata.Network,
			Inbound:         inboundTag(k.Metadata.Type),
			SourceIP:        k.Metadata.SourceIP,
			SourcePort:      portNumber(k.Metadata.SourcePort),
			Host:            k.Metadata.Host,
			DestinationIP:   k.Metadata.DestinationIP,
			DestinationPort: portNumber(k.Metadata.DestinationPort),
			Rule:            k.Rule,
			RulePayload:     k.RulePayload,
			UploadBytes:     k.Upload,
			DownloadBytes:   k.Download,
			Start:           k.Start,
		}
		if len(k.Chains) > 0 {
			conn.Chain = slices.Clone(k.Chains)
			conn.Exit = k.Chains[0]
		}
		out.Connections = append(out.Connections, conn)
	}
	slices.SortStableFunc(out.Connections, func(a, b model.Connection) int {
		if c := b.Start.Compare(a.Start); c != 0 {
			return c
		}
		return strings.Compare(a.ID, b.ID)
	})
	return out
}

// inboundTag 内核把入站写成「类型/标签」,取第一个 / 之后的标签;没有 / 时整串就是类型名。
func inboundTag(t string) string {
	if _, tag, found := strings.Cut(t, "/"); found {
		return tag
	}
	return t
}

// portNumber 端口字符串换算为整数,不合法(非数字或越界)为 0。
func portNumber(s string) int {
	n, err := strconv.Atoi(strings.TrimSpace(s))
	if err != nil || n < 0 || n > 65535 {
		return 0
	}
	return n
}

func badMessage(kind string) *model.Error {
	return model.Errorf(model.CodeInternal, "内核 %s 消息的格式不符合预期", kind)
}
