// hot_replace_outbounds:运行中替换出站。PUT /wayfinder/outbounds,请求体
// {"endpoints":[…],"outbounds":[…],"remove":["tag",…]}(出站与 endpoint 为完整定义,被依赖的排在前面)。
//
// 先把能查的查完再动手:定义读不懂、缺标签、请求内重名、既定义又删除、要删的不存在、依赖不存在或排在依赖它的定义之后
// → 400;没随请求一起重建的组引用了被替换或被删除的成员、要删的仍被别的出站 / endpoint / DNS 服务器 / 路由规则依赖、
// 要删默认出站 → 409。这两种都整单不改动。然后按顺序建立 endpoint、出站(同名替换、没有的新增),再按 remove 顺序删除;中途建立失败
// 回 500,message 说明已经做了哪些。被替换或删除的标签清掉延迟记录;重建的 selector 恢复原来的选择,原选中已不在组内时
// 回落到组内首选并记进缓存文件。成功回 200:{"created":[…],"replaced":[…],"removed":[…],"ms":<耗时>}。

package clashapi

import (
	"context"
	stdjson "encoding/json"
	"net/http"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/sagernet/sing-box/adapter"
	"github.com/sagernet/sing-box/log"
	"github.com/sagernet/sing-box/option"
	"github.com/sagernet/sing-box/protocol/group"
	"github.com/sagernet/sing-box/route/rule"
	E "github.com/sagernet/sing/common/exceptions"
	"github.com/sagernet/sing/common/json"
	"github.com/sagernet/sing/service"

	"github.com/go-chi/chi/v5"
	"github.com/go-chi/render"
)

const wayfinderReplaceBodyLimit = 16 << 20

func init() {
	registerWayfinderCapability("hot_replace_outbounds")
	registerWayfinderRoutes(func(server *Server, r chi.Router) {
		r.Put("/outbounds", putWayfinderOutbounds(server))
	})
}

// 同一时刻只做一次替换。
var wayfinderReplaceAccess sync.Mutex

type wayfinderReplaceRequest struct {
	Endpoints []stdjson.RawMessage `json:"endpoints"`
	Outbounds []stdjson.RawMessage `json:"outbounds"`
	Remove    []string             `json:"remove"`
}

type wayfinderReplaceResult struct {
	Created  []string `json:"created"`
	Replaced []string `json:"replaced"`
	Removed  []string `json:"removed"`
	Ms       int64    `json:"ms"`
	Message  string   `json:"message,omitempty"`
}

// wayfinderDefinition 请求里的一项定义。
type wayfinderDefinition struct {
	endpoint     bool
	kind         string
	tag          string
	options      any
	dependencies []string
}

type wayfinderReplaceError struct {
	status  int
	message string
}

func putWayfinderOutbounds(server *Server) func(w http.ResponseWriter, r *http.Request) {
	return func(w http.ResponseWriter, r *http.Request) {
		start := time.Now()
		var request wayfinderReplaceRequest
		decoder := stdjson.NewDecoder(http.MaxBytesReader(w, r.Body, wayfinderReplaceBodyLimit))
		decoder.DisallowUnknownFields()
		if err := decoder.Decode(&request); err != nil {
			render.Status(r, http.StatusBadRequest)
			render.JSON(w, r, newError("invalid request body: "+err.Error()))
			return
		}
		wayfinderReplaceAccess.Lock()
		defer wayfinderReplaceAccess.Unlock()
		definitions, failure := wayfinderPlanReplace(server, request)
		if failure != nil {
			render.Status(r, failure.status)
			render.JSON(w, r, newError(failure.message))
			return
		}
		result, err := wayfinderApplyReplace(server, definitions, request.Remove)
		result.Ms = time.Since(start).Milliseconds()
		if err != nil {
			result.Message = err.Error()
			render.Status(r, http.StatusInternalServerError)
		}
		render.JSON(w, r, result)
	}
}

// wayfinderPlanReplace 读懂并校验整张请求;返回 nil 错误时可以动手。
func wayfinderPlanReplace(server *Server, request wayfinderReplaceRequest) ([]wayfinderDefinition, *wayfinderReplaceError) {
	badRequest := func(message ...any) *wayfinderReplaceError {
		return &wayfinderReplaceError{status: http.StatusBadRequest, message: E.New(message...).Error()}
	}
	conflict := func(message ...any) *wayfinderReplaceError {
		return &wayfinderReplaceError{status: http.StatusConflict, message: E.New(message...).Error()}
	}

	var definitions []wayfinderDefinition
	for index, raw := range request.Endpoints {
		parsed, err := json.UnmarshalExtendedContext[option.Endpoint](server.ctx, raw)
		if err != nil {
			return nil, badRequest("endpoints[", index, "]: ", err)
		}
		definitions = append(definitions, wayfinderDefinition{
			endpoint: true, kind: parsed.Type, tag: parsed.Tag, options: parsed.Options,
			dependencies: wayfinderOptionDependencies(parsed.Options),
		})
	}
	for index, raw := range request.Outbounds {
		parsed, err := json.UnmarshalExtendedContext[option.Outbound](server.ctx, raw)
		if err != nil {
			return nil, badRequest("outbounds[", index, "]: ", err)
		}
		definitions = append(definitions, wayfinderDefinition{
			kind: parsed.Type, tag: parsed.Tag, options: parsed.Options,
			dependencies: wayfinderOptionDependencies(parsed.Options),
		})
	}
	if len(definitions) == 0 && len(request.Remove) == 0 {
		return nil, badRequest("nothing to replace or remove")
	}

	defined := make(map[string]int, len(definitions))
	for index, definition := range definitions {
		if definition.tag == "" {
			return nil, badRequest("definition ", index, " has no tag")
		}
		if _, duplicated := defined[definition.tag]; duplicated {
			return nil, badRequest("tag defined twice: ", definition.tag)
		}
		_, isEndpoint := server.endpoint.Get(definition.tag)
		if wayfinderExists(server, definition.tag) && isEndpoint != definition.endpoint {
			return nil, badRequest("tag ", definition.tag, " cannot change between outbound and endpoint")
		}
		defined[definition.tag] = index
	}
	removing := make(map[string]bool, len(request.Remove))
	for _, tag := range request.Remove {
		if _, isDefined := defined[tag]; isDefined {
			return nil, badRequest("tag both defined and removed: ", tag)
		}
		if removing[tag] {
			return nil, badRequest("tag removed twice: ", tag)
		}
		if !wayfinderExists(server, tag) {
			return nil, badRequest("outbound to remove not found: ", tag)
		}
		removing[tag] = true
	}
	for index, definition := range definitions {
		for _, dependency := range definition.dependencies {
			if removing[dependency] {
				return nil, badRequest(definition.tag, " depends on ", dependency, ", which is being removed")
			}
			if position, isDefined := defined[dependency]; isDefined {
				if position >= index {
					return nil, badRequest(definition.tag, " depends on ", dependency, ", which must be defined before it")
				}
				continue
			}
			if !wayfinderExists(server, dependency) {
				return nil, badRequest(definition.tag, " depends on missing outbound ", dependency)
			}
		}
	}

	if defaultOutbound := server.outbound.Default(); defaultOutbound != nil && removing[defaultOutbound.Tag()] {
		return nil, conflict("cannot remove the default outbound ", defaultOutbound.Tag())
	}
	for _, current := range wayfinderCurrentOutbounds(server) {
		tag := current.Tag()
		if _, rebuilt := defined[tag]; rebuilt || removing[tag] {
			continue
		}
		_, isGroup := current.(adapter.OutboundGroup)
		for _, dependency := range current.Dependencies() {
			if removing[dependency] {
				return nil, conflict(tag, " still depends on ", dependency, "; rebuild or remove it in the same request")
			}
			if _, replaced := defined[dependency]; replaced && isGroup && wayfinderExists(server, dependency) {
				return nil, conflict("group ", tag, " references ", dependency, ", which is replaced; rebuild the group in the same request")
			}
		}
	}
	if transports := service.FromContext[adapter.DNSTransportManager](server.ctx); transports != nil {
		for _, transport := range transports.Transports() {
			for _, dependency := range transport.Dependencies() {
				if removing[dependency] {
					return nil, conflict("dns server ", transport.Tag(), " still depends on ", dependency)
				}
			}
		}
	}
	// 路由规则也按标签指向出站:删掉后命中这条规则的连接会报出站不存在。
	if server.router != nil {
		for index, routeRule := range server.router.Rules() {
			if tag := wayfinderRuleOutbound(routeRule.Action()); removing[tag] {
				return nil, conflict("route rule[", index, "] still routes to ", tag)
			}
		}
	}
	return definitions, nil
}

// wayfinderRuleOutbound 是路由规则的动作指向的出站标签(route 与 bypass 两种动作带出站),别的动作为空串。
func wayfinderRuleOutbound(action adapter.RuleAction) string {
	switch action := action.(type) {
	case *rule.RuleActionRoute:
		return action.Outbound
	case *rule.RuleActionBypass:
		return action.Outbound
	}
	return ""
}

// wayfinderApplyReplace 依次建立与删除;出错时停下,结果里列出已完成的部分。
func wayfinderApplyReplace(server *Server, definitions []wayfinderDefinition, remove []string) (wayfinderReplaceResult, error) {
	result := wayfinderReplaceResult{Created: []string{}, Replaced: []string{}, Removed: []string{}}
	logFactory := service.FromContext[log.Factory](server.ctx)
	if logFactory == nil {
		logFactory = log.NewNOPFactory()
	}
	queue := wayfinderProbeQueue(server)
	stopped := func(err error, what string) error {
		return E.Cause(err, what, " (done: created [", strings.Join(result.Created, ", "), "], replaced [",
			strings.Join(result.Replaced, ", "), "], removed [", strings.Join(result.Removed, ", "), "])")
	}
	for _, definition := range definitions {
		previous, existed := server.outbound.Outbound(definition.tag)
		var previousSelection string
		if previousGroup, isGroup := previous.(adapter.OutboundGroup); existed && isGroup {
			previousSelection = previousGroup.Now()
		}
		ctx := adapter.WithContext(server.ctx, &adapter.InboundContext{Outbound: definition.tag})
		var err error
		if definition.endpoint {
			logger := logFactory.NewLogger("endpoint/" + definition.kind + "[" + definition.tag + "]")
			err = server.endpoint.Create(ctx, server.router, logger, definition.tag, definition.kind, definition.options)
		} else {
			logger := logFactory.NewLogger("outbound/" + definition.kind + "[" + definition.tag + "]")
			err = server.outbound.Create(ctx, server.router, logger, definition.tag, definition.kind, definition.options)
		}
		if err != nil {
			return result, stopped(err, "create "+definition.tag)
		}
		if existed {
			queue.Forget(definition.tag)
			result.Replaced = append(result.Replaced, definition.tag)
		} else {
			result.Created = append(result.Created, definition.tag)
		}
		if created, loaded := server.outbound.Outbound(definition.tag); loaded {
			if selector, isSelector := created.(*group.Selector); isSelector {
				wayfinderRestoreSelection(server.ctx, selector, previousSelection)
			}
		}
	}
	for _, tag := range remove {
		var err error
		if _, isEndpoint := server.endpoint.Get(tag); isEndpoint {
			err = server.endpoint.Remove(tag)
		} else {
			err = server.outbound.Remove(tag)
		}
		if err != nil {
			return result, stopped(err, "remove "+tag)
		}
		queue.Forget(tag)
		result.Removed = append(result.Removed, tag)
	}
	return result, nil
}

// wayfinderRestoreSelection 重建的 selector 恢复替换前的选择;原选中已不在组内时保留 Start 选好的首选并记进缓存文件。
func wayfinderRestoreSelection(ctx context.Context, selector *group.Selector, previous string) {
	if previous == "" || selector.Now() == previous {
		return
	}
	if slices.Contains(selector.All(), previous) {
		selector.SelectOutbound(previous)
		return
	}
	if cacheFile := service.FromContext[adapter.CacheFile](ctx); cacheFile != nil {
		_ = cacheFile.StoreSelected(selector.Tag(), selector.Now())
	}
}

// wayfinderOptionDependencies 一项定义依赖的出站:detour,以及 selector / urltest 组的成员与 selector 的默认成员。
func wayfinderOptionDependencies(options any) []string {
	var dependencies []string
	if wrapper, isWrapper := options.(option.DialerOptionsWrapper); isWrapper {
		if detour := wrapper.TakeDialerOptions().Detour; detour != "" {
			dependencies = append(dependencies, detour)
		}
	}
	switch groupOptions := options.(type) {
	case *option.SelectorOutboundOptions:
		dependencies = append(dependencies, groupOptions.Outbounds...)
		if groupOptions.Default != "" {
			dependencies = append(dependencies, groupOptions.Default)
		}
	case *option.URLTestOutboundOptions:
		dependencies = append(dependencies, groupOptions.Outbounds...)
	}
	return dependencies
}

func wayfinderExists(server *Server, tag string) bool {
	_, found := server.outbound.Outbound(tag)
	return found
}

// wayfinderCurrentOutbounds 当前全部出站与 endpoint。
func wayfinderCurrentOutbounds(server *Server) []adapter.Outbound {
	current := slices.Clone(server.outbound.Outbounds())
	for _, endpoint := range server.endpoint.Endpoints() {
		current = append(current, endpoint)
	}
	return current
}
