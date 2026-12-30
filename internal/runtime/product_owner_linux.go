//go:build linux

package runtime

import (
	"context"
	json "encoding/json/v2"
	"io"
	"net"
	"net/http"
	"path/filepath"
	"slices"
	"sync/atomic"
	"time"

	"golang.org/x/sys/unix"
	"wayfinder/internal/apiregistry"
	"wayfinder/internal/remote"
	"wayfinder/internal/remote/changeplan"
	"wayfinder/internal/remote/readpreview"
	"wayfinder/internal/remote/trustprep"
)

type ownerPeerKey struct{}

func ownerPeer(ctx context.Context, conn net.Conn) context.Context {
	u, ok := conn.(*net.UnixConn)
	if !ok {
		return ctx
	}
	fd, err := u.SyscallConn()
	if err != nil {
		return ctx
	}
	root := false
	if err = fd.Control(func(fd uintptr) {
		cred, err := unix.GetsockoptUcred(int(fd), unix.SOL_SOCKET, unix.SO_PEERCRED)
		root = err == nil && cred != nil && cred.Uid == 0 && cred.Pid > 0
	}); err != nil || !root {
		return ctx
	}
	return context.WithValue(ctx, ownerPeerKey{}, true)
}

type productOwnerAdmin struct {
	panelPort                             int
	preflight                             *ownerPreflight
	strictRejections, operationRejections ownerRejectionReader
	ready                                 *atomic.Pointer[productOwnerAdmin]
	unavailable                           []string
	trust                                 *trustprep.Store
	refs                                  []readpreview.ApprovedObject
	grants                                []remote.ProductStrictPreviewGrant
	operations                            []remote.ProductOperationGrant
	diagnostic                            string
	replacement, recovery                 bool
	router, pin, identity, issuer         string
	origin, audience                      string
	connector                             *remote.ConnectorReady
	samples                               *remote.IsolatedReadObservations
}
type ownerCredentials interface {
	CurrentLocalSession(*http.Request) ([32]byte, error)
	ReauthenticateLocalSession(*http.Request, string) ([32]byte, error)
}
type ownerAction struct {
	Action     string                       `json:"action"`
	Password   string                       `json:"password"`
	Device     string                       `json:"device,omitempty"`
	Target     string                       `json:"target,omitempty"`
	Reference  string                       `json:"reference,omitempty"`
	Code       string                       `json:"code,omitempty"`
	Scope      []string                     `json:"scope,omitempty"`
	Issuer     string                       `json:"issuer,omitempty"`
	Subject    string                       `json:"subject,omitempty"`
	Operations []trustprep.MaintenanceScope `json:"operations,omitempty"`
}

// The command and its fresh password check have the same lifetime. No
// approval, cookie or caller-provided grant survives the request.
func (o productOwnerAdmin) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	auth, ok := apiregistry.CurrentAuthenticator().(ownerCredentials)
	if !ok || r.Context().Value(ownerPeerKey{}) != true || r.Method != "POST" || r.URL.RequestURI() != "/control" ||
		r.Host != "localhost" || len(r.Header.Values("Origin")) != 0 || len(r.Header.Values("Cookie")) != 1 ||
		r.Header.Get("Content-Type") != "application/json" || r.Context().Err() != nil {
		http.NotFound(w, r)
		return
	}
	raw, err := io.ReadAll(http.MaxBytesReader(w, r.Body, 8192))
	defer clear(raw)
	var req ownerAction
	if err != nil || json.Unmarshal(raw, &req, json.RejectUnknownMembers(true)) != nil || len(req.Password) < 1 || len(req.Password) > 1024 {
		http.Error(w, "invalid owner request", 400)
		return
	}
	result, err := o.perform(r, &req, auth)
	if err != nil {
		http.Error(w, "owner request denied", 403)
		return
	}
	b, err := json.Marshal(result)
	if err != nil {
		http.Error(w, "owner service unavailable", 503)
		return
	}
	defer clear(b)
	w.Header().Set("Content-Type", "application/json")
	_, _ = w.Write(b)
}

func (o productOwnerAdmin) perform(r *http.Request, q *ownerAction, auth ownerCredentials) (any, error) {
	ctx := r.Context()
	binding, err := auth.ReauthenticateLocalSession(r, q.Password)
	q.Password = ""
	if err != nil || binding == [32]byte{} || ctx.Err() != nil {
		return nil, trustprep.ErrDenied
	}
	if o.ready != nil {
		if current := o.ready.Load(); current != nil {
			o = *current
		}
	}
	// Never grant authority against a missing, partial or unverified graph.
	if len(o.unavailable) != 0 {
		switch q.Action {
		case "status", "diagnostics", "support", "preflight", "devices", "denials", "recoveryStatus", "freeze", "revoke", "cancel",
			"withdrawReplacement", "withdrawMaintenance", "withdrawStrict", "withdrawDiagnostic", "disableRecovery":
		default:
			return nil, trustprep.ErrDenied
		}
	}
	stillCurrent := func(c context.Context) error {
		if ctx.Err() != nil || c != ctx {
			return trustprep.ErrDenied
		}
		current, e := auth.CurrentLocalSession(r)
		if e != nil || current != binding {
			return trustprep.ErrDenied
		}
		return nil
	}
	consumed := false
	admin := trustprep.NewAdmin(o.trust, func(c context.Context, operation string) error {
		if consumed || operation == "" {
			return trustprep.ErrDenied
		}
		consumed = true
		return stillCurrent(c)
	})
	ok := struct {
		OK bool `json:"ok"`
	}{true}
	switch q.Action {
	case "status":
		return admin.Status(ctx)
	case "denials":
		return o.denials(ctx, admin, stillCurrent)
	case "preflight":
		if _, e := admin.Status(ctx); e != nil {
			return nil, trustprep.ErrDenied
		}
		report := o.preflight.run(ctx)
		if stillCurrent(ctx) != nil {
			return nil, trustprep.ErrDenied
		}
		return report, nil
	case "diagnostics", "support":
		status, e := admin.Status(ctx)
		if e != nil || o.samples == nil {
			return nil, trustprep.ErrDenied
		}
		// A TCP listener is only local reachability evidence. Never let a
		// caller select a host or use it as external Access evidence.
		listener := "unknown"
		if o.identity == "/etc/wayfinder-remote-product/state/router-identity" {
			listener = "unreachable"
			d := net.Dialer{Timeout: 250 * time.Millisecond}
			if conn, e := d.DialContext(ctx, "tcp4", "127.0.0.1:24876"); e == nil {
				_ = conn.Close()
				listener = "listening"
			}
		}
		connector, at := o.connector.Sample(ctx)
		access, handshake, read, sane := o.samples.Layers()
		if !sane {
			connector, at = "unknown", time.Time{}
		}
		var free *uint64
		var fs unix.Statfs_t
		if o.identity != "" && unix.Statfs(filepath.Dir(o.identity), &fs) == nil && fs.Bsize > 0 &&
			uint64(fs.Bavail) <= ^uint64(0)/uint64(fs.Bsize) {
			v := uint64(fs.Bavail) * uint64(fs.Bsize) >> 20
			free = &v
		}
		panel := ownerPanelHealth(ctx, o.panelPort)
		panelAt := time.Now()
		kernel := ownerKernelHealth(ctx)
		kernelAt := time.Now()
		d := ownerDiagnostics{
			ownerBinding: o.binding(), Audience: o.audience, ClockSane: sane, FreeMiB: free,
			Armed: status.Armed, Frozen: status.Frozen, Ingress: listener,
			Connector: connector, ConnectorAt: ownerStamp(at), Access: ownerStamp(access),
			Handshake: ownerStamp(handshake), ScopedRead: ownerStamp(read), CheckedAt: ownerStamp(time.Now()),
			Replacement: o.replacement, Recovery: o.recovery, Objects: o.allowedRefs(),
			Unavailable: o.unavailable, Panel: panel, Kernel: kernel,
		}
		if sane {
			if panel != "unknown" {
				d.PanelAt = ownerStamp(panelAt)
			}
			if kernel != "unknown" {
				d.KernelAt = ownerStamp(kernelAt)
			}
		}
		var reply any = d
		if q.Action == "support" {
			reply = supportReport(ctx, d)
		}
		if stillCurrent(ctx) != nil {
			return nil, trustprep.ErrDenied
		}
		return reply, nil
	case "reset":
		if o.pin == "" || q.Reference != o.pin || o.identity == "" {
			return nil, trustprep.ErrDenied
		}
		if e := admin.Reset(ctx); e != nil {
			return nil, e
		}
		return rotateProductIdentity(o.identity, o.pin)
	case "devices":
		return admin.Devices(ctx)
	case "pending":
		return admin.PendingPairs(ctx)
	case "thaw":
		return ok, admin.Thaw(ctx)
	case "arm":
		if o.identity != "" {
			_, pin, err := remote.LoadIdentity(o.identity)
			if err != nil || pin != o.pin {
				return nil, trustprep.ErrDenied
			}
		}
		return ok, admin.Arm(ctx)
	case "freeze":
		return ok, admin.Freeze(ctx)
	case "revoke":
		return ok, admin.Revoke(ctx, q.Device)
	case "grantReplacement", "withdrawReplacement":
		if o.replacement || q.Action == "withdrawReplacement" {
			return ok, admin.SetLabSelfReplacement(ctx, q.Device, q.Action == "grantReplacement")
		}
	case "grantDeviceAdmin":
		return ok, admin.SetLabAuthorizationAdmin(ctx, true, q.Device, []trustprep.MaintenanceScope{{Action: "device.revoke", Targets: []string{"catalog"}}})
	case "grantOperations":
		if len(q.Operations) < 1 || len(q.Operations) > 13 {
			return nil, trustprep.ErrDenied
		}
		elevated := false
		for _, scope := range q.Operations {
			for _, target := range scope.Targets {
				permitted := slices.ContainsFunc(o.operations, func(g remote.ProductOperationGrant) bool {
					return g.DeviceID == q.Device && string(g.Action) == scope.Action && slices.Contains(g.Targets, target)
				})
				if scope.Action == "strict.changeExit" {
					permitted = slices.ContainsFunc(o.grants, func(g remote.ProductStrictPreviewGrant) bool {
						return g.DeviceID == q.Device && slices.Contains(g.Targets, target)
					})
				}
				if scope.Action == "device.invite" {
					permitted = o.replacement && target == "catalog"
				}
				if scope.Action == "device.revoke" {
					permitted = target == "catalog"
				}
				if !permitted {
					return nil, trustprep.ErrDenied
				}
			}
			switch scope.Action {
			case "chain.edit", "chain.update", "exit.replaceSecret", "device.revoke", "device.invite", "subscription.replaceSecret":
				elevated = true
			}
		}
		if elevated {
			return ok, admin.SetLabAuthorizationAdmin(ctx, true, q.Device, q.Operations)
		}
		return ok, admin.SetLabMaintenance(ctx, true, q.Device, q.Operations)
	case "withdrawMaintenance":
		return ok, admin.WithdrawLabMaintenance(ctx, q.Device)
	case "recoveryStatus":
		return admin.RecoveryStatus(ctx)
	case "rotateRecovery":
		if o.recovery && q.Issuer == o.issuer {
			material, e := admin.RotateRecovery(ctx, q.Device, q.Issuer, q.Subject, q.Scope)
			if e != nil {
				return nil, e
			}
			code, ok := material.TakeCodeForLocalDisplay()
			if !ok {
				return nil, trustprep.ErrDenied
			}
			return struct {
				Code string `json:"code"`
			}{code}, nil
		}
	case "confirmRecoverySaved":
		if o.recovery {
			return ok, admin.ConfirmRecoverySaved(ctx, q.Code)
		}
	case "disableRecovery":
		return ok, admin.DisableRecovery(ctx)
	case "cancel":
		return ok, admin.Cancel(ctx, q.Reference)
	case "confirm":
		return ok, admin.Confirm(ctx, q.Reference, q.Device, q.Code)
	case "invite":
		for _, target := range q.Scope {
			if target != "catalog" && !slices.ContainsFunc(o.refs, func(ref readpreview.ApprovedObject) bool { return target == ref.RemoteID }) {
				return nil, trustprep.ErrDenied
			}
		}
		invitation, e := admin.Invite(ctx, q.Scope)
		if e != nil || o.origin == "" {
			return invitation, e
		}
		return struct {
			trustprep.Invitation
			Binding ownerBinding `json:"binding"`
		}{invitation, o.binding()}, nil
	case "grantStrict":
		for _, rule := range o.grants {
			if rule.DeviceID == q.Device && slices.Contains(rule.Targets, q.Target) {
				return ok, admin.SetLabMaintenance(ctx, true, q.Device, []trustprep.MaintenanceScope{{Action: string(changeplan.ChangeProtectedExit), Targets: []string{q.Target}}})
			}
		}
	case "withdrawStrict":
		return ok, admin.WithdrawLabMaintenance(ctx, q.Device)
	case "grantDiagnostic":
		if o.diagnostic != "" && q.Target == o.diagnostic {
			return ok, admin.SetProductDiagnosticScope(ctx, true, q.Device, []string{q.Target})
		}
	case "withdrawDiagnostic":
		return ok, admin.SetProductDiagnosticScope(ctx, true, q.Device, nil)
	}
	return nil, trustprep.ErrDenied
}

type ownerRejectionReader func(context.Context, func(context.Context) error) ([]changeplan.Rejection, error)

type ownerDenial struct {
	At        time.Time `json:"at"`
	Source    string    `json:"source"`
	Action    string    `json:"action"`
	Reason    string    `json:"reason"`
	DeviceRef string    `json:"deviceRef,omitempty"`
}

// The authority and both transaction engines keep separate bounded,
// in-memory histories. This view exists only during the local request.
func (o productOwnerAdmin) denials(ctx context.Context, admin *trustprep.Admin, current func(context.Context) error) ([]ownerDenial, error) {
	denied, err := admin.Denied(ctx)
	if err != nil {
		return nil, err
	}
	out := make([]ownerDenial, 0, len(denied))
	for _, r := range denied {
		out = append(out, ownerDenial{r.At, "authority", r.Action, r.Reason, r.DeviceRef})
	}
	for _, source := range []struct {
		name string
		read ownerRejectionReader
	}{
		{"strict", o.strictRejections}, {"operations", o.operationRejections},
	} {
		if source.read == nil {
			continue
		}
		records, err := source.read(ctx, current)
		if err != nil {
			return nil, err
		}
		for _, r := range records {
			out = append(out, ownerDenial{r.UTC, source.name, r.Operation, r.Reason, r.DeviceRef})
		}
	}
	if err := current(ctx); err != nil {
		return nil, err
	}
	slices.Reverse(out)
	slices.SortStableFunc(out, func(a, b ownerDenial) int { return b.At.Compare(a.At) })
	return out[:min(len(out), 128)], nil
}
