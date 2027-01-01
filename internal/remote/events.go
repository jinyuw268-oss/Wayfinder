package remote

import (
	"context"
	"crypto/tls"
	"io"
	"reflect"
	"time"

	"wayfinder/internal/remote/readpreview"
)

const EventsSubprotocol = "wayfinder-events-v1.1"
const EventsAction = "events.subscribe"

type eventsRequest struct {
	RequestID string             `json:"requestId"`
	Action    string             `json:"action"`
	Topic     readpreview.Action `json:"topic"`
	TargetID  string             `json:"targetId"`
}

type eventFrame struct {
	RequestID  string                `json:"requestId"`
	Kind       string                `json:"kind"`
	Topic      readpreview.Action    `json:"topic"`
	Epoch      string                `json:"epoch"`
	Sequence   uint64                `json:"sequence"`
	SnapshotAt string                `json:"snapshotAt"`
	Data       *readpreview.Snapshot `json:"data,omitempty"`
}

func (s *Server) EnableIsolatedReadEvents(explicit bool) error {
	if s == nil || !explicit || s.read == nil || s.events {
		return readpreview.ErrUnsupported
	}
	s.events = true
	return nil
}

func (p readSession) events(ctx context.Context, wire *tls.Conn, ready Ready, live func() bool, waitClose func(context.Context)) {
	ready.ProtocolMinor = 1
	ready.Capabilities = append(p.lab.source.Capabilities(), EventsAction)
	if !live() || writeFrame(wire, ready) != nil {
		return
	}
	var req eventsRequest
	if readFrame(wire, &req) != nil || !live() || req.Action != EventsAction ||
		!ident.MatchString(req.RequestID) || !ident.MatchString(req.TargetID) ||
		!p.lab.store.Allows(p.permit, "snapshot.get", req.TargetID) {
		return
	}
	// The subscription is the only client frame. Replace the request deadline
	// with the stream lifetime so an idle peer can receive the full window.
	if wire.SetReadDeadline(time.Time{}) != nil {
		return
	}
	ctx, cancel := context.WithCancel(ctx)
	done := make(chan struct{})
	go func() {
		defer close(done)
		var extra [1]byte
		// Both TLS close_notify and a normal WebSocket close report EOF. Only
		// after the TLS reader has finished can we wait for the outer close.
		if n, err := wire.Read(extra[:]); n == 0 && err == io.EOF && ctx.Err() == nil {
			waitClose(ctx)
		}
		cancel()
	}()
	defer func() {
		cancel()
		_ = wire.SetDeadline(time.Now())
		<-done
	}()
	updates, coalesced, stop, err := p.lab.source.SettingsChanges(ctx, req.Topic, req.TargetID)
	if err != nil {
		return
	}
	defer stop()
	stream := readpreview.NewLabProjection(true, func(ctx context.Context, _ readpreview.Action, id string) bool {
		return ctx.Err() == nil && live() && p.lab.store.Allows(p.permit, "snapshot.get", id)
	}, p.lab.source.Fetch)
	read := func() (readpreview.Snapshot, error) {
		return stream.Read(ctx, req.Topic, req.TargetID, 1, 1, ready.Capabilities)
	}
	snap, err := read()
	if err != nil || !live() {
		return
	}
	epoch := randomID(18)
	cursor := uint64(0)
	lastAt := snap.SnapshotAt
	makeFrame := func(kind string, v *readpreview.Snapshot) eventFrame {
		return eventFrame{req.RequestID, kind, req.Topic, epoch, cursor, timeField(lastAt), v}
	}
	// First deliver a complete snapshot. Later steps emit typed data only
	// when visible rows changed, never raw revision churn for other objects.
	if writeFrame(wire, makeFrame("snapshot", &snap)) != nil {
		return
	}
	heartbeat := time.NewTicker(6 * time.Second)
	defer heartbeat.Stop()
	end := time.NewTimer(20 * time.Second)
	defer end.Stop()
	var telemetry <-chan time.Time
	if p.lab.product {
		poll := time.NewTicker(2 * time.Second)
		defer poll.Stop()
		telemetry = poll.C
	}
	for sent := 0; sent < 20; {
		select {
		case <-ctx.Done():
			return
		case <-end.C:
			_ = wire.CloseWrite()
			return
		case <-heartbeat.C:
			if !live() || !p.lab.store.Allows(p.permit, "snapshot.get", req.TargetID) ||
				boundedEvent(wire, makeFrame("heartbeat", nil)) != nil {
				return
			}
		case <-telemetry:
			// Runtime protection can change without rewriting settings.
			fresh, err := read()
			if err != nil || !live() {
				return
			}
			if sameEventRows(fresh.Rows, snap.Rows) {
				continue
			}
			snap = fresh
			lastAt = snap.SnapshotAt
			cursor++
			if boundedEvent(wire, makeFrame("snapshot", &snap)) != nil {
				return
			}
			sent++
		case <-updates:
			collapsed := coalesced()
			fresh, err := read()
			if err != nil || !live() {
				return
			}
			if sameEventRows(fresh.Rows, snap.Rows) {
				continue
			}
			snap = fresh
			lastAt = fresh.SnapshotAt
			cursor++
			kind := "snapshot"
			if collapsed {
				kind = "resync"
			}
			if boundedEvent(wire, makeFrame(kind, &snap)) != nil {
				return
			}
			sent++
		}
	}
	_ = wire.CloseWrite()
}

func sameEventRows(a, b []readpreview.Row) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		left, right := a[i], b[i]
		left.LastChecked, right.LastChecked = nil, nil
		if !reflect.DeepEqual(left, right) {
			return false
		}
	}
	return true
}

func boundedEvent(wire *tls.Conn, event eventFrame) error {
	if err := wire.SetWriteDeadline(time.Now().Add(1500 * time.Millisecond)); err != nil {
		return err
	}
	return writeFrame(wire, event)
}
