// expected_status 的内核管理接口部分:单节点与组测速接受 expected=<写法>(补丁 0031 接入),写错回 400。
// 写法与判定见 common/urltest 的 wayfinder_expected_status.go;urltest 组用自己的 expected_status 选项。

package clashapi

import (
	"net/http"

	"github.com/sagernet/sing-box/common/urltest"

	"github.com/go-chi/render"
)

func init() {
	registerWayfinderCapability("expected_status")
}

// wayfinderExpectedParam 读取测速接口的 expected 参数;写法不对时已回 400,ok 为 false。
func wayfinderExpectedParam(w http.ResponseWriter, r *http.Request) (urltest.StatusSet, bool) {
	expected, err := urltest.ParseStatusSet(r.URL.Query().Get("expected"))
	if err != nil {
		render.Status(r, http.StatusBadRequest)
		render.JSON(w, r, newError("invalid expected: "+err.Error()))
		return urltest.StatusSet{}, false
	}
	return expected, true
}
