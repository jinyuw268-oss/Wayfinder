package strictprobe

import (
	"context"
	"net"
)

type roundPermissionKey struct{}

type roundPermission struct {
	key   RoundKey
	check func(context.Context, RoundKey) bool
}

// MeasureGuarded retains the local session and exact coordinator pin along
// the measurement. The authorization check must do bounded in-memory work
// only and must not hold a manager lock across the probe.
func (e *RoundEngine) MeasureGuarded(ctx context.Context, key RoundKey, check func(context.Context, RoundKey) bool) (Observation, error) {
	if ctx == nil || check == nil {
		return Observation{}, ErrRoundUnavailable
	}
	return e.Measure(context.WithValue(ctx, roundPermissionKey{}, roundPermission{key, check}), key)
}

func roundPermitted(ctx context.Context, key RoundKey) bool {
	if ctx == nil || ctx.Err() != nil {
		return false
	}
	p, present := ctx.Value(roundPermissionKey{}).(roundPermission)
	return !present || (p.key == key && p.check(ctx, key) && ctx.Err() == nil)
}

// Retain the same application authorization at the actual transport
// boundary as well as the independent socket owner's live capabilities.
type roundConn struct {
	net.Conn
	ctx context.Context
	key RoundKey
}

func (c roundConn) Read(b []byte) (int, error) {
	if !roundPermitted(c.ctx, c.key) {
		_ = c.Conn.Close()
		return 0, ErrRoundUnavailable
	}
	return c.Conn.Read(b)
}

func (c roundConn) Write(b []byte) (int, error) {
	if !roundPermitted(c.ctx, c.key) {
		_ = c.Conn.Close()
		return 0, ErrRoundUnavailable
	}
	return c.Conn.Write(b)
}

// HasGuardedRound requires a real session/coordinator guard; an absent one is never authorization for the Linux owner.
func HasGuardedRound(ctx context.Context, k RoundKey) bool {
	if ctx == nil {
		return false
	}
	_, ok := ctx.Value(roundPermissionKey{}).(roundPermission)
	return ok && roundPermitted(ctx, k)
}
