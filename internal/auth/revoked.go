package auth

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"time"
)

// 已退出会话的作废表:内存里一份,持久化到 <DataDir>/auth-revoked.json(0600、原子写)。
// 条目保留到该会话的任何令牌都已过期为止;超过 maxRevoked 条时改为轮换会话密钥并清空。
const (
	revokedFileName = "auth-revoked.json"
	revokedVersion  = 1
	maxRevoked      = 1024
	maxRevokedBytes = 1 << 20 // 读取上限,超过视为损坏
)

// revokedList 会话 id → 条目到期时刻。不带锁,由 service.mu 保护。
type revokedList map[[sessionIDLen]byte]time.Time

type revokedEntry struct {
	ID    string    `json:"id"`
	Until time.Time `json:"until"`
}

type revokedFile struct {
	Version int            `json:"version"`
	Entries []revokedEntry `json:"entries"`
}

var idEncoding = base64.RawURLEncoding.Strict()

func (l revokedList) has(id [sessionIDLen]byte, now time.Time) bool {
	until, ok := l[id]
	return ok && now.Before(until)
}

// prune 去掉已到期的条目。
func (l revokedList) prune(now time.Time) {
	for id, until := range l {
		if !now.Before(until) {
			delete(l, id)
		}
	}
}

// encode 输出文件内容;条目按到期时刻、id 排序,内容确定。
func (l revokedList) encode() []byte {
	f := revokedFile{Version: revokedVersion, Entries: make([]revokedEntry, 0, len(l))}
	for id, until := range l {
		f.Entries = append(f.Entries, revokedEntry{ID: idEncoding.EncodeToString(id[:]), Until: until.UTC()})
	}
	slices.SortFunc(f.Entries, func(a, b revokedEntry) int {
		if c := a.Until.Compare(b.Until); c != 0 {
			return c
		}
		return bytes.Compare([]byte(a.ID), []byte(b.ID))
	})
	data, _ := json.Marshal(f) // 只含字符串与时间,不会失败
	return append(data, '\n')
}

// readRevoked 读取作废表文件:不存在时为空表;内容损坏、版本不对或条目过多时返回错误。
// 已到期的条目直接丢掉;到期时刻不会晚于 now + 绝对有效期。
func readRevoked(path string, now time.Time) (revokedList, error) {
	f, err := os.Open(path)
	if errors.Is(err, fs.ErrNotExist) {
		return revokedList{}, nil
	}
	if err != nil {
		return nil, err
	}
	defer f.Close()
	data, err := io.ReadAll(io.LimitReader(f, maxRevokedBytes+1))
	if err != nil {
		return nil, err
	}
	if len(data) > maxRevokedBytes {
		return nil, errors.New("auth: revoked-session file too large")
	}
	var doc revokedFile
	if err := json.Unmarshal(data, &doc); err != nil {
		return nil, fmt.Errorf("auth: revoked-session file: %w", err)
	}
	if doc.Version != revokedVersion {
		return nil, fmt.Errorf("auth: revoked-session file version %d", doc.Version)
	}
	l := revokedList{}
	limit := now.Add(absoluteTTL)
	for _, e := range doc.Entries {
		raw, err := idEncoding.DecodeString(e.ID)
		if err != nil || len(raw) != sessionIDLen || e.Until.IsZero() {
			return nil, errors.New("auth: revoked-session file has a bad entry")
		}
		if !now.Before(e.Until) {
			continue
		}
		var id [sessionIDLen]byte
		copy(id[:], raw)
		l[id] = minTime(e.Until, limit)
	}
	if len(l) > maxRevoked {
		return nil, errors.New("auth: revoked-session file has too many entries")
	}
	return l, nil
}

func minTime(a, b time.Time) time.Time {
	if a.Before(b) {
		return a
	}
	return b
}

// writeFileAtomic 原子写入:同目录临时文件(os.CreateTemp 建出即 0600)→ fsync → 改名覆盖 → fsync 目录。
func writeFileAtomic(path string, data []byte) (err error) {
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(dir, "."+filepath.Base(path)+".*.tmp")
	if err != nil {
		return err
	}
	defer func() {
		if err != nil {
			_ = tmp.Close()
			_ = os.Remove(tmp.Name())
		}
	}()
	if _, err = tmp.Write(data); err != nil {
		return err
	}
	if err = tmp.Sync(); err != nil {
		return err
	}
	if err = tmp.Close(); err != nil {
		return err
	}
	if err = os.Rename(tmp.Name(), path); err != nil {
		return err
	}
	return syncDir(dir)
}

// syncDir 让目录项(改名)落盘;Windows 不支持对目录 fsync,跳过。
func syncDir(dir string) error {
	if runtime.GOOS == "windows" {
		return nil
	}
	d, err := os.Open(dir)
	if err != nil {
		return err
	}
	defer d.Close()
	return d.Sync()
}
