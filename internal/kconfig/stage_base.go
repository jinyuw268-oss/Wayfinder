package kconfig

import (
	"context"

	C "github.com/sagernet/sing-box/constant"
	"github.com/sagernet/sing-box/option"

	"wayfinder/internal/model"
)

// stageBase 日志与直连 / 拒绝出站(StageBase)。
type stageBase struct{}

func (stageBase) Name() string { return "kernel.base" }

func (stageBase) Stage() Stage { return StageBase }

func (stageBase) Contribute(_ context.Context, in *Input, cfg *Config) error {
	level, err := logLevel(in.Settings.Kernel.LogLevel)
	if err != nil {
		return err
	}
	cfg.Options.Log = &option.LogOptions{Level: level}
	// 直连与拒绝放在出站列表最前面。
	cfg.Options.Outbounds = append(baseOutbounds(), cfg.Options.Outbounds...)
	return nil
}

// defaultLogLevel 设置里没写日志级别时用的级别。
const defaultLogLevel = "warn"

// logLevel 只认 debug / info / warn / error,空值按 warn。
func logLevel(s string) (string, error) {
	switch s {
	case "":
		return defaultLogLevel, nil
	case "debug", "info", "warn", "error":
		return s, nil
	}
	return "", model.Errorf(model.CodeBadRequest, "内核日志级别不合法：%q（可选 debug、info、warn、error）", s)
}

// baseOutbounds 直连(TagDirect)与拒绝(TagReject)出站。
func baseOutbounds() []option.Outbound {
	return []option.Outbound{
		{Type: C.TypeDirect, Tag: TagDirect, Options: &option.DirectOutboundOptions{}},
		{Type: C.TypeBlock, Tag: TagReject, Options: &option.StubOptions{}},
	}
}
