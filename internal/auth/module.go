package auth

import (
	"context"
	"errors"
	"net/http"
	"sync/atomic"
	"time"

	"wayfinder/internal/apiregistry"
	"wayfinder/internal/ports"
	"wayfinder/internal/settings"
)

// current 运行中的鉴权模块;模块启动前与停止后为 nil,此时鉴权与鉴权接口一律回 unavailable。
var current atomic.Pointer[service]

func init() {
	settings.RegisterDefaults(settings.SectionAuth, func(doc *settings.Document) {
		doc.Auth = settings.Auth{} // 出厂没有访问密码,首次打开面板时设置
	})
	apiregistry.SetAuthenticator(authenticator{})
	apiregistry.Handle(apiregistry.EpAuthState, withService((*service).handleState))
	apiregistry.Handle(apiregistry.EpAuthSetup, withService((*service).handleSetup))
	apiregistry.Handle(apiregistry.EpAuthLogin, withService((*service).handleLogin))
	apiregistry.Handle(apiregistry.EpAuthLogout, withService((*service).handleLogout))
	apiregistry.Handle(apiregistry.EpAuthChangePassword, withService((*service).handleChangePassword))
	ports.RegisterModule(ports.Module{Name: "auth", Order: ports.OrderAuth, Start: startModule, Stop: stopModule})
	ports.RegisterCommand(ports.Command{
		Name:    "reset-password",
		Summary: "清除访问密码并让全部会话失效；加参数 - 时从标准输入第一行读新密码并直接设置",
		Run:     runResetPassword,
	})
}

// authenticator 登记给 httpserver 的鉴权实现,转给运行中的模块。
type authenticator struct{}

func (authenticator) Authenticate(r *http.Request) error {
	s := current.Load()
	if s == nil {
		return errNotReady
	}
	return s.authenticate(r)
}

func withService(h func(*service, http.ResponseWriter, *http.Request) error) apiregistry.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) error {
		s := current.Load()
		if s == nil {
			return errNotReady
		}
		return h(s, w, r)
	}
}

// startModule 接上设置存储、载入鉴权数据与作废表、登记变更回调、启动定时清理。
// 设置存储暂时取不到或读取失败时不让面板启动失败:记下原因,之后每个请求都会重试(期间回 unavailable)。
func startModule(ctx context.Context, env *ports.Env) error {
	s := newService(env.Hub, env.Paths.DataDir, env.Logger, time.Now)
	if !current.CompareAndSwap(nil, s) {
		return errors.New("auth: module already running")
	}
	if err := s.refresh(ctx); err != nil {
		s.log.Warn("auth: auth data not loaded yet; will retry on demand", "err", err)
	}
	s.startSweeper()
	return nil
}

func stopModule(context.Context) error {
	if s := current.Swap(nil); s != nil {
		s.close()
	}
	return nil
}
