package settings

// 设置模块:模块名 "settings",启动顺序 ports.OrderSettings。
//
// Start:Open(env.Paths.DataDir) 并 ports.Provide[Store];订阅存储的变化,每次变化以
// model.EventSettingsChanged(data 为 model.SettingsChange)发到 ports.Bus。事件里的部分列表去掉 "auth",
// 只有 auth 变化时不发。Bus 在发事件的那一刻经 Hub 查找,取不到时只记 debug 日志,不影响启动。
// 另起后台检查:约每 2 秒看一次数据文件是否被其他进程(重置密码、导入旧数据等子命令)改写,
// 改写了就重新载入并通知。Start 的 ctx 取消或调用 Stop 时后台检查停止;Stop 同时取消订阅。

import (
	"context"
	"errors"
	"log/slog"
	"sync"
	"time"

	"wayfinder/internal/model"
	"wayfinder/internal/ports"
)

// externalCheckInterval 后台检查外部改写的间隔。
const externalCheckInterval = 2 * time.Second

// newTicker 后台检查的节拍来源;测试里换成手动触发。
var newTicker = func(d time.Duration) (<-chan time.Time, func()) {
	t := time.NewTicker(d)
	return t.C, t.Stop
}

func init() {
	ports.RegisterModule(ports.Module{
		Name:  "settings",
		Order: ports.OrderSettings,
		Start: settingsModule.start,
		Stop:  settingsModule.stop,
	})
}

type module struct {
	mu     sync.Mutex
	cancel context.CancelFunc
	done   chan struct{}
	unsub  func()
}

var settingsModule = &module{}

func (m *module) start(ctx context.Context, env *ports.Env) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.cancel != nil {
		return errors.New("设置模块已在运行")
	}
	st, err := Open(env.Paths.DataDir)
	if err != nil {
		return err
	}
	ports.Provide[Store](env.Hub, st)

	log := env.Logger
	if log == nil {
		log = slog.Default()
	}
	hub := env.Hub
	unsub := st.Subscribe(func(c Change) { publishChange(hub, log, c) })

	bg, cancel := context.WithCancel(ctx)
	done := make(chan struct{})
	fst, checkable := st.(*fileStore)
	tick, stopTick := newTicker(externalCheckInterval)
	go func() {
		defer close(done)
		defer stopTick()
		for {
			select {
			case <-bg.Done():
				return
			case <-tick:
				if checkable {
					fst.checkExternal(bg)
				}
			}
		}
	}()
	m.cancel, m.done, m.unsub = cancel, done, unsub
	return nil
}

func (m *module) stop(ctx context.Context) error {
	m.mu.Lock()
	cancel, done, unsub := m.cancel, m.done, m.unsub
	m.cancel, m.done, m.unsub = nil, nil, nil
	m.mu.Unlock()
	if cancel == nil {
		return nil
	}
	cancel()
	unsub()
	select {
	case <-done:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

// publishChange 把一次变化发到事件总线;auth 不进事件,只有 auth 变化时不发。
func publishChange(hub *ports.Hub, log *slog.Logger, c Change) {
	sections := make([]string, 0, len(c.Sections))
	for _, s := range c.Sections {
		if s != SectionAuth {
			sections = append(sections, string(s))
		}
	}
	if len(sections) == 0 {
		return
	}
	bus, err := ports.Lookup[ports.Bus](hub)
	if err != nil {
		log.Debug("event bus not available; settings change not published", "revision", c.Revision, "err", err)
		return
	}
	bus.Publish(model.Event{
		Type: model.EventSettingsChanged,
		Data: model.SettingsChange{Revision: c.Revision, Sections: sections},
	})
}
