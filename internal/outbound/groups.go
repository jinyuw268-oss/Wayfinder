package outbound

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"net/http"
	"slices"

	"wayfinder/internal/apiregistry"
	"wayfinder/internal/model"
	"wayfinder/internal/ports"
	"wayfinder/internal/settings"
)

func init() {
	apiregistry.Handle(apiregistry.EpNodesList, listNodes)
	apiregistry.Handle(apiregistry.EpGroupsList, listGroups)
	apiregistry.Handle(apiregistry.EpGroupsCreate, createGroup)
	apiregistry.Handle(apiregistry.EpGroupsUpdate, updateGroup)
	apiregistry.Handle(apiregistry.EpGroupsDelete, deleteGroup)
	apiregistry.Handle(apiregistry.EpGroupsReorder, reorderGroups)
	apiregistry.Handle(apiregistry.EpProxiesGet, getProxies)
	apiregistry.Handle(apiregistry.EpProxiesSelect, selectMember)
}

func errGroupNotFound() *model.Error {
	return model.NewError(model.CodeNotFound, "节点组不存在")
}

func loadDoc(ctx context.Context) (*settings.Document, error) {
	store, err := ports.Use[settings.Store](ctx)
	if err != nil {
		return nil, err
	}
	return store.Load(ctx)
}

// currentNodes 当前有效节点;NodeSource 未接线时返回 unavailable。
func currentNodes(ctx context.Context) ([]ports.NodeDefinition, error) {
	src, err := ports.Use[ports.NodeSource](ctx)
	if err != nil {
		return nil, err
	}
	return src.Nodes(ctx)
}

func listNodes(w http.ResponseWriter, r *http.Request) error {
	ctx := r.Context()
	defs, err := currentNodes(ctx)
	if err != nil {
		return err
	}
	doc, err := loadDoc(ctx)
	if err != nil {
		return err
	}
	return apiregistry.OK(w, nodeViews(doc, defs, latestProbes(ctx, nodeNames(defs))))
}

func listGroups(w http.ResponseWriter, r *http.Request) error {
	doc, err := loadDoc(r.Context())
	if err != nil {
		return err
	}
	return apiregistry.OK(w, doc.Groups)
}

func createGroup(w http.ResponseWriter, r *http.Request) error {
	ctx := r.Context()
	var in model.Group
	if err := apiregistry.DecodeJSON(r, &in); err != nil {
		return err
	}
	store, err := ports.Use[settings.Store](ctx)
	if err != nil {
		return err
	}
	nodes, err := currentNodes(ctx)
	if err != nil {
		return err
	}
	var saved model.Group
	_, err = store.Update(ctx, func(doc *settings.Document) error {
		g := cloneGroup(in)
		g.ID = newGroupID(doc)
		if err := checkGroup(&g, doc, nodes, nil); err != nil {
			return err
		}
		g.Mark = settings.NextLineMark(doc)
		doc.Groups = append(doc.Groups, g)
		saved = g
		return nil
	})
	if err != nil {
		return err
	}
	requestApply(ctx, fmt.Sprintf("group created: %q", saved.Name))
	return apiregistry.Created(w, saved)
}

func updateGroup(w http.ResponseWriter, r *http.Request) error {
	ctx := r.Context()
	id := r.PathValue("id")
	var in model.Group
	if err := apiregistry.DecodeJSON(r, &in); err != nil {
		return err
	}
	store, err := ports.Use[settings.Store](ctx)
	if err != nil {
		return err
	}
	nodes, err := currentNodes(ctx)
	if err != nil {
		return err
	}
	var saved model.Group
	_, err = store.Update(ctx, func(doc *settings.Document) error {
		i := groupIndex(doc, id)
		if i < 0 {
			return errGroupNotFound()
		}
		old := doc.Groups[i]
		g := cloneGroup(in)
		g.ID = id
		if err := checkGroup(&g, doc, nodes, &old); err != nil {
			return err
		}
		mark, err := settings.MergeLineMark(doc, old.Mark, g.Mark)
		if err != nil {
			return err
		}
		g.Mark = mark
		doc.Groups[i] = g
		saved = g
		return nil
	})
	if err != nil {
		return err
	}
	requestApply(ctx, fmt.Sprintf("group updated: %q", saved.Name))
	return apiregistry.OK(w, saved)
}

func deleteGroup(w http.ResponseWriter, r *http.Request) error {
	ctx := r.Context()
	id := r.PathValue("id")
	store, err := ports.Use[settings.Store](ctx)
	if err != nil {
		return err
	}
	var name string
	_, err = store.Update(ctx, func(doc *settings.Document) error {
		i := groupIndex(doc, id)
		if i < 0 {
			return errGroupNotFound()
		}
		name = doc.Groups[i].Name
		doc.Groups = slices.Delete(doc.Groups, i, i+1)
		if where := referencesTo(doc, model.MemberRef{Kind: model.RefGroup, ID: id}); len(where) > 0 {
			return model.Errorf(model.CodeConflict, "节点组「%s」仍被引用：%s；请先解除这些引用", name, summarize(where))
		}
		return nil
	})
	if err != nil {
		return err
	}
	requestApply(ctx, fmt.Sprintf("group deleted: %q", name))
	return apiregistry.NoContent(w)
}

func reorderGroups(w http.ResponseWriter, r *http.Request) error {
	ctx := r.Context()
	var in model.OrderRequest
	if err := apiregistry.DecodeJSON(r, &in); err != nil {
		return err
	}
	store, err := ports.Use[settings.Store](ctx)
	if err != nil {
		return err
	}
	_, err = store.Update(ctx, func(doc *settings.Document) error {
		groups, err := reorder(doc.Groups, in.IDs)
		if err != nil {
			return err
		}
		doc.Groups = groups
		return nil
	})
	if err != nil {
		return err
	}
	return apiregistry.NoContent(w)
}

// reorder 按 ids 重排;ids 须恰好是现有全部组 id 的一个排列。
func reorder(groups []model.Group, ids []string) ([]model.Group, error) {
	bad := model.NewError(model.CodeBadRequest, "排序须恰好列出现有的全部节点组，且每个只出现一次")
	if len(ids) != len(groups) {
		return nil, bad
	}
	out := make([]model.Group, 0, len(groups))
	used := make([]bool, len(groups))
	for _, id := range ids {
		i := slices.IndexFunc(groups, func(g model.Group) bool { return g.ID == id })
		if i < 0 || used[i] {
			return nil, bad
		}
		used[i] = true
		out = append(out, groups[i])
	}
	return out, nil
}

func newGroupID(doc *settings.Document) string {
	for {
		var b [8]byte
		_, _ = rand.Read(b[:])
		id := "g-" + hex.EncodeToString(b[:])
		if groupIndex(doc, id) < 0 {
			return id
		}
	}
}

// cloneGroup 深拷贝,使校验时的规整不改动请求原值。
func cloneGroup(g model.Group) model.Group {
	g.Members = cloneMembers(g.Members)
	g.Lanes = slices.Clone(g.Lanes)
	for i := range g.Lanes {
		g.Lanes[i].Members = cloneMembers(g.Lanes[i].Members)
	}
	return g
}

func cloneMembers(m model.GroupMembers) model.GroupMembers {
	m.Refs = slices.Clone(m.Refs)
	m.SubscriptionIDs = slices.Clone(m.SubscriptionIDs)
	return m
}
