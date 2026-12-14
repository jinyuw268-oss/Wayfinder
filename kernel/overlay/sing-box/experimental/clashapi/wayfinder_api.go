// 本仓库的内核扩展接口:挂在内核管理接口(Clash API)的 /wayfinder/ 下,与上游接口共用同一套鉴权。
//
// 每项扩展能力在自己的文件里于 init() 中登记能力名(registerWayfinderCapability)和路由
// (registerWayfinderRoutes),不改动别的能力的文件。GET /wayfinder/capabilities 列出本内核编入的能力,
// 取值与面板的 model.KernelCapability 一致,供面板探测。

package clashapi

import (
	"net/http"
	"slices"
	"sync"

	"github.com/go-chi/chi/v5"
	"github.com/go-chi/render"
)

var (
	wayfinderAccess       sync.Mutex
	wayfinderCapabilities []string
	wayfinderRoutes       []func(server *Server, r chi.Router)
)

// registerWayfinderCapability 登记一项已编入本内核的扩展能力;重复登记只算一次。
func registerWayfinderCapability(name string) {
	wayfinderAccess.Lock()
	defer wayfinderAccess.Unlock()
	if !slices.Contains(wayfinderCapabilities, name) {
		wayfinderCapabilities = append(wayfinderCapabilities, name)
	}
}

// registerWayfinderRoutes 登记 /wayfinder/ 下的路由。mount 拿到的 r 已限定在 /wayfinder 前缀下并经过鉴权;
// 路由在内核管理接口建立时装上,所以要在 init() 里登记。
func registerWayfinderRoutes(mount func(server *Server, r chi.Router)) {
	wayfinderAccess.Lock()
	defer wayfinderAccess.Unlock()
	wayfinderRoutes = append(wayfinderRoutes, mount)
}

// wayfinderCapabilityList 返回已登记能力的有序副本;一项都没有时是空数组,不是 null。
func wayfinderCapabilityList() []string {
	wayfinderAccess.Lock()
	defer wayfinderAccess.Unlock()
	list := append([]string{}, wayfinderCapabilities...)
	slices.Sort(list)
	return list
}

// setupWayfinderAPI 由上游 NewServer 在鉴权分组里调用(补丁 0001-wayfinder-api)。
func (s *Server) setupWayfinderAPI(r chi.Router) {
	wayfinderAccess.Lock()
	mounts := slices.Clone(wayfinderRoutes)
	wayfinderAccess.Unlock()
	r.Route("/wayfinder", func(r chi.Router) {
		r.Get("/capabilities", getWayfinderCapabilities)
		for _, mount := range mounts {
			mount(s, r)
		}
	})
}

func getWayfinderCapabilities(w http.ResponseWriter, r *http.Request) {
	render.JSON(w, r, wayfinderCapabilityList())
}
