//go:build linux

package strictproxy

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os"
	"sync"
	"time"

	"golang.org/x/sys/unix"
	"wayfinder/internal/model"
)

type PairConsoleConfig struct {
	Device          string
	ApprovalMinutes int
}

var pairConsoleLock sync.Mutex

func (c PairConsoleConfig) Review(ctx context.Context, op string, raw json.RawMessage) (any, error) {
	var q struct {
		Decision pairDecision
		Digest   [32]byte
	}
	if !pairConsoleLock.TryLock() {
		return nil, errPair
	}
	defer pairConsoleLock.Unlock()
	if c.ApprovalMinutes < 1 || c.ApprovalMinutes > 1440 || !idPattern.MatchString(c.Device) || json.Unmarshal(raw, &q) != nil {
		return nil, errPair
	}
	v := q.Decision
	data, e := json.Marshal(v)
	if e != nil || sha256.Sum256(data) != q.Digest || v.Before.ID != c.Device || v.After.ID != c.Device || v.Issued.After(time.Now()) || time.Since(v.Issued) > time.Minute {
		return nil, errPair
	}
	switch v.Action {
	case model.StrictPairReview, model.StrictPairWithdraw, model.StrictPairLeave:
		if op != "review" {
			return nil, errPair
		}
	case model.StrictPairReturn:
		if op != "return" || v.After != v.Before {
			return nil, errPair
		}
	default:
		return nil, errPair
	}
	// Only a controlling terminal can approve. Flush stale input first and
	// require a fresh typed challenge, never an argument or redirected pipe.
	tty, e := os.OpenFile("/dev/tty", os.O_RDWR|unix.O_NOCTTY|unix.O_NONBLOCK, 0)
	if e != nil {
		return nil, errPair
	}
	defer tty.Close()
	fd := int(tty.Fd())
	term, e := unix.IoctlGetTermios(fd, unix.TCGETS)
	if e != nil || term.Lflag&unix.ICANON == 0 || unix.IoctlSetInt(fd, unix.TCFLSH, unix.TCIFLUSH) != nil {
		return nil, errPair
	}
	printed, _ := json.MarshalIndent(v, "", "  ")
	phrase := "APPROVE " + hex.EncodeToString(q.Digest[:8])
	duration := time.Duration(c.ApprovalMinutes) * time.Minute
	if v.Action != model.StrictPairReview {
		duration = 30 * time.Second
	}
	if _, e := fmt.Fprintf(tty, "\n请核对设备、主备节点、端口、固定目标和本次操作。确认有效期 %s。\n%s\n确认请逐字输入 %s 并回车，其他输入拒绝。\n", duration, printed, phrase); e != nil {
		return nil, errPair
	}
	polls := []unix.PollFd{{Fd: int32(fd), Events: unix.POLLIN}}
	for ctx.Err() == nil {
		n, e := unix.Poll(polls, 100)
		if e == unix.EINTR {
			continue
		}
		if e != nil {
			return nil, errPair
		}
		if n == 0 {
			continue
		}
		var input [128]byte
		n, e = unix.Read(fd, input[:])
		if e != nil || !bytes.Equal(input[:n], []byte(phrase+"\n")) || ctx.Err() != nil {
			return nil, errPair
		}
		at := time.Now().UTC()
		return signedDecision{Digest: q.Digest, At: at, Until: at.Add(duration), Confirmed: true}, nil
	}
	return nil, errPair
}

type ProtectionDrill = drillReply

func (v drillReply) Matches(raw json.RawMessage) bool {
	var q struct{ Device, Seal string }
	if json.Unmarshal(raw, &q) != nil || q.Device != v.Device || !idPattern.MatchString(v.Device) || q.Seal != v.Seal || len(q.Seal) != 64 || v.At.After(time.Now()) || time.Since(v.At) > 24*time.Hour {
		return false
	}
	return v.OutageMillis == nil || *v.OutageMillis >= 0 && *v.OutageMillis <= 86400000
}
