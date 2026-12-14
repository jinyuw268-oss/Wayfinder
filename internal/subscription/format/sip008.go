package format

import (
	"encoding/json"
	"errors"
	"strings"

	"github.com/sagernet/sing-box/option"

	"wayfinder/internal/model"
)

// sip008Server SIP008 servers 列表里的一项(server_port 也接受字符串)。
type sip008Server struct {
	Remarks    string          `json:"remarks"`
	Server     string          `json:"server"`
	ServerPort json.RawMessage `json:"server_port"`
	Password   string          `json:"password"`
	Method     string          `json:"method"`
	Plugin     string          `json:"plugin"`
	PluginOpts string          `json:"plugin_opts"`
}

// readSIP008 读 SIP008 的 servers 列表;单条写错只报告该条。
func readSIP008(raw json.RawMessage) (Result, error) {
	res := Result{Kind: KindSIP008}
	var list []json.RawMessage
	if err := json.Unmarshal(raw, &list); err != nil {
		return Result{}, errSIP008List
	}
	for _, one := range list {
		var s sip008Server
		if err := json.Unmarshal(one, &s); err != nil {
			res.Items = append(res.Items, Item{Type: "ss", Reason: "条目格式有误"})
			continue
		}
		e, err := sip008Entry(s)
		if err == nil {
			err = checkEntry(e)
		}
		if err != nil {
			res.Items = append(res.Items, Item{Name: strings.TrimSpace(s.Remarks), Type: "ss", Reason: reasonText(err)})
			continue
		}
		res.Items = append(res.Items, Item{Entry: e, Name: e.Name, Type: "ss"})
	}
	return res, nil
}

var errSIP008List = errors.New("SIP008 的 servers 不是列表")

func sip008Entry(s sip008Server) (*Entry, error) {
	portText := strings.Trim(strings.TrimSpace(string(s.ServerPort)), `"`)
	if portText == "" || portText == "null" {
		return nil, reason("缺少端口")
	}
	port, ok := parsePort(portText)
	if !ok {
		return nil, reason("端口无效")
	}
	server := strings.TrimSpace(s.Server)
	if err := checkServer(server, port); err != nil {
		return nil, err
	}
	opts := &option.ShadowsocksOutboundOptions{
		ServerOptions: option.ServerOptions{Server: server, ServerPort: port},
		Method:        normalizeSSMethod(s.Method),
		Password:      s.Password,
	}
	if strings.TrimSpace(s.Plugin) != "" {
		p, err := readSSPlugin(s.Plugin, s.PluginOpts)
		if err != nil {
			return nil, err
		}
		opts.Plugin, opts.PluginOptions = p.name, p.options()
	}
	return newEntry(s.Remarks, model.NodeShadowsocks, opts), nil
}
