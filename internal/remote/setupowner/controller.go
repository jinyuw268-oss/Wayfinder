// Package setupowner connects a single authenticated LAN setup session to
// the existing local authority. It does not accept HTTP requests or cookies.
package setupowner

import (
	"context"
	"errors"
	"slices"
	"time"

	s "wayfinder/internal/remote/localsetup"
	"wayfinder/internal/remote/trustprep"
)

var ErrBusy = errors.New("another authorization is in progress")

type Progress struct {
	Stage, URL, Email, Code string
	Zones                   []string
}

type Flow interface {
	Progress() Progress
	Select(string) error
	Cancel()
	Done() <-chan struct{}
}

type Profile struct {
	Trust      *trustprep.Store
	Details    s.Details
	Labels     map[string]string
	Operations []trustprep.MaintenanceScope
}

type Controller struct {
	// A nil profile means that no owner has been installed. An error means
	// an existing owner cannot be used. Never try to replace it.
	Profile func(device string) (*Profile, error)
	Start   func(context.Context, string, func() bool) (Flow, error)
}

type session struct {
	*Controller
	ctx         context.Context
	current     func() bool
	pin, device string
	epoch       uint64
	admin       *trustprep.Admin
	profile     *Profile
	job         Flow
	ref         string
	maintain    bool
}

// Serve must be entered after the OPAQUE proof for wire. Authentication is
// channel-local and cannot be resumed by returning a handle to the router.
func (c *Controller) Serve(ctx context.Context, wire *s.Channel, valid func() bool) {
	if ctx == nil || wire == nil || valid == nil || c == nil || c.Profile == nil {
		return
	}
	life, cancel := context.WithDeadline(ctx, wire.End)
	stop := context.AfterFunc(life, func() { _ = wire.NetConn().Close() })
	defer stop()
	a := &session{Controller: c, ctx: life, current: valid, pin: wire.Pin}
	watching := false
	defer func() {
		a.discard()
		cancel()
		if a.job != nil {
			a.job.Cancel()
			<-a.job.Done()
		}
	}()
	for {
		req, e := wire.Receive()
		if e != nil || !a.live() {
			return
		}
		reply := a.dispatch(req)
		if !watching && a.profile != nil {
			watching = true
			go watchRevocation(life, cancel, a.profile.Trust, a.device)
		}
		if !a.live() || wire.Send(reply) != nil {
			return
		}
		if reply.State == "bound" {
			waitForPhoneClose(wire)
			return
		}
		if reply.State == "cancelled" || reply.State == "error" && reply.Reason != "already" {
			return
		}
	}
}

// The phone closes after reading the complete receipt. Leave the relay time
// to deliver queued bytes before teardown closes both directions. Cancellation
// and revocation still close the transport immediately. Any data ends the wait
// without decoding another request or changing the committed approval.
func waitForPhoneClose(wire *s.Channel) {
	until := time.Now().Add(1500 * time.Millisecond)
	if wire.End.Before(until) {
		until = wire.End
	}
	// A TLS read can itself write an alert. Bound both directions.
	if wire.SetDeadline(until) == nil {
		var extra [1]byte
		_, _ = wire.Read(extra[:])
	}
}

func watchRevocation(ctx context.Context, cancel context.CancelFunc, store *trustprep.Store, device string) {
	for {
		changed, ok := store.EnrollmentWatch(device)
		if !ok {
			cancel()
			return
		}
		select {
		case <-ctx.Done():
			return
		case <-changed:
		}
	}
}

func (a *session) live() bool {
	if a.ctx.Err() != nil || !a.current() {
		return false
	}
	if a.profile == nil {
		return true
	}
	_, ok := a.profile.Trust.EnrollmentWatch(a.device)
	return ok
}

func (a *session) discard() {
	if a.ref != "" && a.profile != nil {
		_ = a.profile.Trust.DiscardPhoneInvitation(a.ref, a.device)
	}
	a.ref = ""
}

func (a *session) load() s.Reply {
	profile, err := a.Profile(a.device)
	if err != nil {
		return s.Failure("unavailable")
	}
	if profile == nil {
		if a.job == nil && a.profile == nil {
			return s.Reply{State: "available"}
		}
		return s.Failure("install")
	}
	profile = profile.forConfirmation()
	if profile == nil {
		return s.Failure("unavailable")
	}
	d := profile.Details
	if d.Pin != a.pin || d.Role != "viewer" || !slices.Contains(d.Scope, "catalog") || len(d.Scope) > 16 ||
		!slices.IsSorted(d.Scope) || profile.Trust == nil || len(d.Maintenance) > 0 != (len(profile.Operations) > 0) {
		return s.Failure("unavailable")
	}
	a.profile = profile
	a.admin = trustprep.NewAdmin(profile.Trust, func(ctx context.Context, op string) error {
		if ctx != a.ctx || op == "" || !a.live() {
			return trustprep.ErrDenied
		}
		return nil
	})
	st, e := a.admin.Enrollment(a.ctx)
	if e != nil {
		return s.Failure("unavailable")
	}
	a.epoch = st.Epoch
	return a.status(st)
}

func (a *session) status(st trustprep.EnrollmentState) s.Reply {
	state := "ready"
	if st.Frozen && !st.Initial {
		state = "frozen"
	}
	return s.Reply{State: state, Details: &a.profile.Details}
}

func (a *session) dispatch(q s.Request) s.Reply {
	if !q.Valid() || !a.live() {
		return s.Failure("denied")
	}
	if q.Action == "open" && a.device == "" {
		a.device = q.DeviceID
		return a.load()
	}
	if a.device == "" || q.Action == "open" {
		return s.Failure("invalid")
	}
	if q.Action == "cancel" {
		a.discard()
		return s.Reply{State: "cancelled"}
	}
	if a.profile == nil {
		return a.provision(q)
	}
	st, e := a.admin.Enrollment(a.ctx)
	if e != nil || st.Epoch != a.epoch {
		return s.Failure("expired")
	}
	switch q.Action {
	case "phones":
		return a.phones()
	case "revoke":
		if q.DeviceID == a.device || a.admin.RevokeFromPhone(a.ctx, q.DeviceID, a.device, a.epoch) != nil {
			return s.Failure("denied")
		}
		return a.phones()
	case "thaw":
		if !st.Frozen || st.Initial || !a.enable(st, true) {
			return s.Failure("denied")
		}
		return a.status(trustprep.EnrollmentState{})
	case "invite":
		return a.invite(st, q.Maintain)
	case "confirm":
		if a.ref == "" || a.ref != q.Ref || q.DeviceID != a.device || !st.Armed || st.Frozen {
			return s.Failure("denied")
		}
		var ops []trustprep.MaintenanceScope
		if a.maintain {
			ops = a.profile.Operations
		}
		if a.admin.ConfirmPhone(a.ctx, a.ref, a.device, q.Code, ops) != nil {
			return s.Failure("denied")
		}
		a.ref = ""
		return s.Reply{State: "bound"}
	}
	return s.Failure("invalid")
}

func (a *session) enable(st trustprep.EnrollmentState, explicit bool) bool {
	epoch, e := a.admin.EnableEnrollment(a.ctx, st, explicit, a.device)
	if e != nil {
		return false
	}
	a.epoch = epoch
	return true
}

func (a *session) invite(st trustprep.EnrollmentState, maintain bool) s.Reply {
	if a.ref != "" || st.Frozen && !st.Initial || maintain && len(a.profile.Operations) == 0 {
		return s.Failure("denied")
	}
	devices, e := a.admin.Devices(a.ctx)
	if e != nil {
		return s.Failure("unavailable")
	}
	for _, d := range devices {
		if d.Fingerprint == a.device {
			if d.State == "revoked" {
				return s.Failure("denied")
			}
			if !a.enable(st, false) {
				return s.Failure("denied")
			}
			return s.Failure("already")
		}
	}
	if !a.enable(st, false) {
		return s.Failure("denied")
	}
	invite, e := a.admin.InvitePhone(a.ctx, a.profile.Details.Scope, a.device, a.epoch)
	if e != nil {
		return s.Failure("denied")
	}
	a.ref, a.maintain = invite.Ref, maintain
	return s.Reply{State: "invited", Invitation: invite.Secret, Ref: invite.Ref}
}

func (a *session) phones() s.Reply {
	devices, e := a.admin.Devices(a.ctx)
	if e != nil {
		return s.Failure("unavailable")
	}
	phones := make([]s.Phone, 0, len(devices))
	for _, d := range devices {
		if d.State == "revoked" {
			continue
		}
		role := "viewer"
		switch d.Role {
		case trustprep.LabMaintainer:
			role = "maintainer"
		case trustprep.LabAuthorizationAdmin:
			role = "administrator"
		case trustprep.Viewer:
		default:
			return s.Failure("unavailable")
		}
		phones = append(phones, s.Phone{DeviceID: d.Fingerprint, Alias: d.Alias, Role: role, Self: d.Fingerprint == a.device, RegisteredAt: d.RegisteredAt.UTC().Format(time.RFC3339)})
	}
	return s.Reply{State: "phones", Phones: &phones}
}

func (a *session) provision(q s.Request) s.Reply {
	if a.job == nil {
		if q.Action != "start" || a.Start == nil {
			return s.Failure("unsupported")
		}
		f, e := a.Start(a.ctx, a.device, a.current)
		if errors.Is(e, ErrBusy) {
			return s.Failure("busy")
		}
		if e != nil || f == nil {
			return s.Failure("unavailable")
		}
		a.job = f
	} else if q.Action == "select" {
		st := a.job.Progress()
		if !q.FreeConfirmed || st.Stage != "choose" || !slices.Contains(st.Zones, q.Zone) || a.job.Select(q.Zone) != nil {
			return s.Failure("zone")
		}
		return s.Reply{State: "working"}
	} else if q.Action != "poll" {
		return s.Failure("invalid")
	}
	p := a.job.Progress()
	switch p.Stage {
	case "preparing", "applying":
		return s.Reply{State: "working"}
	case "authorize":
		return s.Reply{State: "authorize", URL: p.URL}
	case "choose":
		if len(p.Zones) == 0 || len(p.Zones) > 256 || p.Email == "" {
			return s.Failure("zone")
		}
		return s.Reply{State: "choose", Email: p.Email, Zones: p.Zones}
	case "ready":
		if p.Code == "cleanup" {
			return s.Failure("cleanup")
		}
		return a.load()
	case "canceled":
		return s.Failure("expired")
	case "failed":
		switch p.Code {
		case "unavailable", "authorize", "account_mfa", "account", "free_required", "login_mfa", "launcher", "zone", "cloud", "conflict", "install", "cleanup":
			return s.Failure(p.Code)
		}
	}
	return s.Failure("unavailable")
}
