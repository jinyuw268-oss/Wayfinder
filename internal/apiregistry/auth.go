package apiregistry

import (
	"net/http"
	"sync"
)

// Authenticator 鉴权中间件接口(internal/auth 实现)。httpserver 对每个 Protected 接口(含实时流的握手)先调用它。
//
// Authenticate 校验请求的会话:通过返回 nil;未登录、会话失效返回 *model.Error(unauthorized);
// 鉴权数据读不到返回 *model.Error(unavailable)。只有真正的鉴权失败才计入登录节流,本方法不计数。
type Authenticator interface {
	Authenticate(r *http.Request) error
}

var (
	authMu sync.RWMutex
	auth   Authenticator
)

// SetAuthenticator 登记鉴权实现(鉴权模块在 init() 或模块 Start 里调用);重复登记会 panic。
func SetAuthenticator(a Authenticator) {
	authMu.Lock()
	defer authMu.Unlock()
	if auth != nil {
		panic("apiregistry: authenticator set twice")
	}
	auth = a
}

// CurrentAuthenticator 返回已登记的鉴权实现;未登记时为 nil(httpserver 对 Protected 接口回 503)。
func CurrentAuthenticator() Authenticator {
	authMu.RLock()
	defer authMu.RUnlock()
	return auth
}
