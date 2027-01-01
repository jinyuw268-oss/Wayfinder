// Package mobile owns the Android process-local handles for local setup.
// Only the initial request accepts a password. No handle travels over the LAN.
package mobile

import (
	"context"
	"crypto/rand"
	"encoding/binary"
	json "encoding/json/v2"
	"errors"
	"net"
	"sync"
	"time"

	s "wayfinder/internal/remote/localsetup"
)

type message struct {
	s.Request
	OpeningID int64  `json:"openingId,omitzero"`
	Locator   string `json:"locator,omitempty"`
	Handle    int64  `json:"handle,omitzero"`
}
type answer struct {
	s.Reply
	Handle int64 `json:"handle,omitzero"`
}

type operation struct {
	wire      *s.Channel
	mu        sync.Mutex
	openingID int64
	timer     *time.Timer
}

type Bridge struct {
	mu      sync.Mutex
	active  map[int64]*operation
	dial    func(context.Context, string, string) (net.Conn, error)
	opening int64
	abort   context.CancelFunc
	early   map[int64]time.Time
}

func New() *Bridge {
	return &Bridge{active: make(map[int64]*operation), dial: (&net.Dialer{Timeout: 5 * time.Second}).DialContext, early: make(map[int64]time.Time)}
}

func (b *Bridge) Close(handle int64) {
	b.retire(handle, nil)
}

// Only the operation that actually retires a live handle can report its
// connection loss. A concurrent close from Android must not request recovery.
func (b *Bridge) retire(handle int64, expected *operation) bool {
	b.mu.Lock()
	if handle > 0 && handle < 1<<52 {
		if b.opening == handle && b.abort != nil {
			b.abort()
			b.mu.Unlock()
			return false
		}
		// Kotlin may cancel between its atomic registration and entering
		// JNI. Never let an old cancellation close a later connection.
		for id, op := range b.active {
			if op.openingID == handle {
				handle = id
				break
			}
		}
		if handle < 1<<52 {
			now := time.Now()
			for id, until := range b.early {
				if !now.Before(until) {
					delete(b.early, id)
				}
			}
			if len(b.early) < 64 {
				b.early[handle] = now.Add(time.Minute)
			}
			b.mu.Unlock()
			return false
		}
	}
	old := b.active[handle]
	if expected != nil && old != expected {
		b.mu.Unlock()
		return false
	}
	delete(b.active, handle)
	b.mu.Unlock()
	if old != nil {
		old.timer.Stop()
		// Do not block lifecycle teardown behind a peer or a pending write.
		_ = old.wire.NetConn().Close()
	}
	return old != nil
}

func (b *Bridge) Exchange(raw, secret []byte) (result []byte) {
	defer clear(secret)
	defer clear(raw)
	var q message
	const fail = `{"state":"error","reason":"invalid"}`
	if len(raw) == 0 || len(raw) > 4096 || len(secret) > 256 ||
		json.Unmarshal(raw, &q, json.RejectUnknownMembers(true)) != nil || !q.Valid() {
		return []byte(fail)
	}
	out := b.run(q, secret)
	rawOut, err := json.Marshal(out)
	if err != nil || len(rawOut) > 256<<10 {
		b.Close(out.Handle)
		return []byte(fail)
	}
	return rawOut
}
func failed(reason string) answer { return answer{Reply: s.Failure(reason)} }

// Local JNI result only. An error string from the wire cannot request recovery.
const (
	confirmReplyLost   = "confirm_reply_lost"
	phonesDisconnected = "phones_disconnected"
)

func localOnly(reply s.Reply) bool {
	return reply.Reason == confirmReplyLost || reply.Reason == phonesDisconnected ||
		reply.State == confirmReplyLost || reply.State == phonesDisconnected
}

func (b *Bridge) run(q message, secret []byte) answer {
	if q.Action == "open" {
		if q.OpeningID <= 0 || q.OpeningID >= 1<<52 || q.Handle != 0 || len(secret) == 0 {
			return failed("invalid")
		}
		return b.open(q, secret)
	}
	if q.OpeningID != 0 || q.Locator != "" || len(secret) != 0 || q.Handle <= 0 {
		return failed("invalid")
	}
	b.mu.Lock()
	op := b.active[q.Handle]
	b.mu.Unlock()
	if op == nil {
		return failed("expired")
	}
	if !op.mu.TryLock() {
		return failed("busy")
	}
	defer op.mu.Unlock()
	if time.Now().After(op.wire.End) {
		b.Close(q.Handle)
		return failed("expired")
	}
	reply, err := op.wire.Call(q.Request)
	if err != nil {
		owned := b.retire(q.Handle, op)
		if q.Action == "phones" && err == s.ErrPhonesDisconnected && owned && time.Now().Before(op.wire.End) {
			return failed(phonesDisconnected)
		}
		if q.Action == "confirm" && err == s.ErrConfirmationReplyLost {
			return failed(confirmReplyLost)
		}
		return failed("network")
	}
	if localOnly(reply) {
		b.Close(q.Handle)
		return failed("invalid")
	}
	if reply.State == "bound" || reply.State == "cancelled" || reply.State == "error" && reply.Reason != "already" {
		b.Close(q.Handle)
	}
	return answer{Reply: reply}
}

func (b *Bridge) open(q message, secret []byte) answer {
	target, err := s.ParseLocator(q.Locator)
	if err != nil {
		return failed("invalid")
	}
	b.mu.Lock()
	if until, exists := b.early[q.OpeningID]; exists {
		delete(b.early, q.OpeningID)
		if time.Now().Before(until) {
			b.mu.Unlock()
			return failed("expired")
		}
	}
	if b.opening != 0 || len(b.active) > 0 {
		b.mu.Unlock()
		return failed("busy")
	}
	ctx, cancel := context.WithCancel(context.Background())
	b.opening, b.abort = q.OpeningID, cancel
	b.mu.Unlock()
	defer func() {
		b.mu.Lock()
		if b.opening == q.OpeningID {
			b.opening, b.abort = 0, nil
		}
		b.mu.Unlock()
		cancel()
	}()
	conn, err := b.dial(ctx, "tcp4", target.String())
	if err != nil {
		return failed("network")
	}
	interrupt := context.AfterFunc(ctx, func() { _ = conn.Close() })
	defer interrupt()
	keep := false
	defer func() {
		if !keep {
			_ = conn.Close()
		}
	}()
	wire, err := s.Connect(conn, secret)
	if errors.Is(err, s.ErrDenied) {
		return failed("denied")
	}
	if err != nil {
		return failed("network")
	}
	reply, err := wire.Call(q.Request)
	if err != nil {
		return failed("network")
	}
	if localOnly(reply) {
		return failed("invalid")
	}
	switch reply.State {
	case "error":
		return answer{Reply: reply}
	case "ready", "available", "frozen":
	default:
		return failed("invalid")
	}
	var buf [8]byte
	rand.Read(buf[:])
	// Exact in JSON, always outside Android JSONObject's Int range.
	handle := int64(binary.BigEndian.Uint64(buf[:])&((1<<52)-1) | (1 << 52))
	b.mu.Lock()
	if ctx.Err() != nil || !interrupt() {
		b.mu.Unlock()
		return failed("expired")
	}
	b.opening, b.abort = 0, nil
	op := &operation{wire: wire, openingID: q.OpeningID}
	b.active[handle] = op
	op.timer = time.AfterFunc(time.Until(wire.End), func() { b.Close(handle) })
	keep = true
	b.mu.Unlock()
	return answer{Reply: reply, Handle: handle}
}
