package subscription

import (
	"net/http"

	"wayfinder/internal/apiregistry"
	"wayfinder/internal/model"
)

func init() {
	apiregistry.Handle(apiregistry.EpSubscriptionsList, handleList)
	apiregistry.Handle(apiregistry.EpSubscriptionsCreate, handleCreate)
	apiregistry.Handle(apiregistry.EpSubscriptionsGet, handleGet)
	apiregistry.Handle(apiregistry.EpSubscriptionsUpdate, handleUpdate)
	apiregistry.Handle(apiregistry.EpSubscriptionsDelete, handleDelete)
	apiregistry.Handle(apiregistry.EpSubscriptionsRefresh, handleRefresh)
	apiregistry.Handle(apiregistry.EpSubscriptionsRefreshAll, handleRefreshAll)
	apiregistry.Handle(apiregistry.EpSubscriptionsReorder, handleReorder)
	apiregistry.Handle(apiregistry.EpSubscriptionsImport, handleImport)
	apiregistry.Handle(apiregistry.EpSubscriptionNodes, handlePreview)
}

// current 返回已启动的订阅服务;未启动时回 unavailable。
func current() (*Service, error) {
	s := active.Load()
	if s == nil {
		return nil, model.NewError(model.CodeUnavailable, "订阅模块未就绪")
	}
	return s, nil
}

func handleList(w http.ResponseWriter, r *http.Request) error {
	svc, err := current()
	if err != nil {
		return err
	}
	views, err := svc.listSubscriptions(r.Context())
	if err != nil {
		return err
	}
	return apiregistry.OK(w, views)
}

func handleCreate(w http.ResponseWriter, r *http.Request) error {
	svc, err := current()
	if err != nil {
		return err
	}
	var in model.SubscriptionInput
	if err := apiregistry.DecodeJSON(r, &in); err != nil {
		return err
	}
	view, err := svc.createSubscription(r.Context(), in)
	if err != nil {
		return err
	}
	return apiregistry.Created(w, view)
}

func handleGet(w http.ResponseWriter, r *http.Request) error {
	svc, err := current()
	if err != nil {
		return err
	}
	view, err := svc.getSubscription(r.Context(), r.PathValue("id"))
	if err != nil {
		return err
	}
	return apiregistry.OK(w, view)
}

func handleUpdate(w http.ResponseWriter, r *http.Request) error {
	svc, err := current()
	if err != nil {
		return err
	}
	var in model.SubscriptionInput
	if err := apiregistry.DecodeJSON(r, &in); err != nil {
		return err
	}
	view, err := svc.updateSubscription(r.Context(), r.PathValue("id"), in)
	if err != nil {
		return err
	}
	return apiregistry.OK(w, view)
}

func handleDelete(w http.ResponseWriter, r *http.Request) error {
	svc, err := current()
	if err != nil {
		return err
	}
	if err := svc.deleteSubscription(r.Context(), r.PathValue("id")); err != nil {
		return err
	}
	return apiregistry.NoContent(w)
}

func handleRefresh(w http.ResponseWriter, r *http.Request) error {
	svc, err := current()
	if err != nil {
		return err
	}
	res, err := svc.refreshSubscription(r.Context(), r.PathValue("id"))
	if err != nil {
		return err
	}
	return apiregistry.OK(w, res)
}

func handleRefreshAll(w http.ResponseWriter, r *http.Request) error {
	svc, err := current()
	if err != nil {
		return err
	}
	results, err := svc.refreshAll(r.Context())
	if err != nil {
		return err
	}
	return apiregistry.OK(w, results)
}

func handleReorder(w http.ResponseWriter, r *http.Request) error {
	svc, err := current()
	if err != nil {
		return err
	}
	var req model.OrderRequest
	if err := apiregistry.DecodeJSON(r, &req); err != nil {
		return err
	}
	if err := svc.reorder(r.Context(), req.IDs); err != nil {
		return err
	}
	return apiregistry.NoContent(w)
}

func handleImport(w http.ResponseWriter, r *http.Request) error {
	svc, err := current()
	if err != nil {
		return err
	}
	var req model.SubscriptionImport
	if err := apiregistry.DecodeJSON(r, &req); err != nil {
		return err
	}
	view, err := svc.importSubscription(r.Context(), req.Name, req.Content)
	if err != nil {
		return err
	}
	return apiregistry.Created(w, view)
}

func handlePreview(w http.ResponseWriter, r *http.Request) error {
	svc, err := current()
	if err != nil {
		return err
	}
	previews, err := svc.previewNodes(r.Context(), r.PathValue("id"))
	if err != nil {
		return err
	}
	return apiregistry.OK(w, previews)
}
