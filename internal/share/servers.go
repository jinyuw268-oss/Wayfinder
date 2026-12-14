package share

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"log/slog"
	"net/http"
	"slices"
	"time"

	"wayfinder/internal/apiregistry"
	"wayfinder/internal/model"
	"wayfinder/internal/ports"
	"wayfinder/internal/settings"
)

// applyTimeout 保存后下发的时限。下发不随请求取消,浏览器关掉也会做完。
const applyTimeout = 2 * time.Minute

// applyReason 下发请求里的触发原因(写日志用)。
const applyReason = "shared servers changed"

// logger 本包的日志,用到时取全局默认日志;测试里换成记录用的日志。
var logger = slog.Default

func init() {
	settings.RegisterDefaults(settings.SectionSharedServers, func(doc *settings.Document) {
		doc.SharedServers = []model.SharedServer{}
	})
	apiregistry.Handle(apiregistry.EpSharedServersList, listServers)
	apiregistry.Handle(apiregistry.EpSharedServersCreate, createServer)
	apiregistry.Handle(apiregistry.EpSharedServersUpdate, updateServer)
	apiregistry.Handle(apiregistry.EpSharedServersDelete, deleteServer)
}

func openStore(ctx context.Context) (settings.Store, error) {
	return ports.Use[settings.Store](ctx)
}

// listServers 按保存顺序返回全部共享网络,密码已抹去。
func listServers(w http.ResponseWriter, r *http.Request) error {
	store, err := openStore(r.Context())
	if err != nil {
		return err
	}
	doc, err := store.Load(r.Context())
	if err != nil {
		return err
	}
	out, err := settings.Redact(doc.SharedServers)
	if err != nil {
		return err
	}
	return apiregistry.OK(w, out)
}

// createServer 校验后追加到末尾;id 由后端生成,请求里的 id 不用。
func createServer(w http.ResponseWriter, r *http.Request) error {
	var in model.SharedServer
	if err := apiregistry.DecodeJSON(r, &in); err != nil {
		return err
	}
	ctx := r.Context()
	store, err := openStore(ctx)
	if err != nil {
		return err
	}
	nodes := knownNodes(ctx, in.Exit)
	var saved model.SharedServer
	if _, err := store.Update(ctx, func(doc *settings.Document) error {
		s, err := validate(doc, in, -1, nodes)
		if err != nil {
			return err
		}
		s.ID = newID(doc.SharedServers)
		doc.SharedServers = append(doc.SharedServers, s)
		saved = s
		return nil
	}); err != nil {
		return err
	}
	apply(ctx)
	return respond(w, http.StatusCreated, saved)
}

// updateServer 整体替换路径 id 指向的共享网络(请求里的 id 不用)。
func updateServer(w http.ResponseWriter, r *http.Request) error {
	id := r.PathValue("id")
	var in model.SharedServer
	if err := apiregistry.DecodeJSON(r, &in); err != nil {
		return err
	}
	ctx := r.Context()
	store, err := openStore(ctx)
	if err != nil {
		return err
	}
	nodes := knownNodes(ctx, in.Exit)
	var saved model.SharedServer
	if _, err := store.Update(ctx, func(doc *settings.Document) error {
		i := indexOf(doc.SharedServers, id)
		if i < 0 {
			return notFound(id)
		}
		s, err := validate(doc, in, i, nodes)
		if err != nil {
			return err
		}
		s.ID = id
		doc.SharedServers[i] = s
		saved = s
		return nil
	}); err != nil {
		return err
	}
	apply(ctx)
	return respond(w, http.StatusOK, saved)
}

// deleteServer 删除路径 id 指向的共享网络。
func deleteServer(w http.ResponseWriter, r *http.Request) error {
	id := r.PathValue("id")
	ctx := r.Context()
	store, err := openStore(ctx)
	if err != nil {
		return err
	}
	if _, err := store.Update(ctx, func(doc *settings.Document) error {
		if indexOf(doc.SharedServers, id) < 0 {
			return notFound(id)
		}
		doc.SharedServers = slices.DeleteFunc(doc.SharedServers, func(s model.SharedServer) bool { return s.ID == id })
		return nil
	}); err != nil {
		return err
	}
	apply(ctx)
	return apiregistry.NoContent(w)
}

// respond 抹去密码后输出一个共享网络。
func respond(w http.ResponseWriter, status int, s model.SharedServer) error {
	out, err := settings.Redact(s)
	if err != nil {
		return err
	}
	return apiregistry.WriteJSON(w, status, out)
}

// apply 每次保存成功后整体下发,等下发结束再回应;内容没有变化时是否需要部署由 Applier 判断。
// 下发不随请求取消(时限 applyTimeout);Applier 未接线或下发报错都只记日志,不影响保存结果。
func apply(ctx context.Context) {
	applier, err := ports.Use[ports.Applier](ctx)
	if err != nil {
		logger().Warn("shared servers saved; applier not wired, settings not sent to the kernel", "err", err)
		return
	}
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), applyTimeout)
	defer cancel()
	if _, err := applier.Apply(ctx, ports.ApplyRequest{Scope: ports.ApplyFull, Reason: applyReason}); err != nil {
		logger().Warn("apply after shared servers change failed", "err", err)
	}
}

func indexOf(list []model.SharedServer, id string) int {
	return slices.IndexFunc(list, func(s model.SharedServer) bool { return s.ID == id })
}

// newID 返回一个不与现有共享网络重复的 16 位十六进制随机 id。
func newID(list []model.SharedServer) string {
	for {
		var b [8]byte
		_, _ = rand.Read(b[:])
		if id := hex.EncodeToString(b[:]); indexOf(list, id) < 0 {
			return id
		}
	}
}
