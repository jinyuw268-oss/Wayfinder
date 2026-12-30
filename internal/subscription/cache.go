package subscription

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"time"

	"wayfinder/internal/model"
)

// 缓存目录保存每条订阅各链接最近一次成功拉到的原始内容与状态,启动时据此恢复节点而不必等网络。
// 布局:<DataDir>/subscriptions/<订阅 id>/meta.json 记状态(只有能直接用作目录名的 id 才有缓存,
// 见 cacheDirFor);每条链接的内容存在以该链接 SHA-256 指纹
// (64 位十六进制)命名的文件里。内容跟着链接走、不跟着位置走:调整链接顺序不会错位,删掉的链接内容随之删除,
// 新链接在拉到之前没有内容。元数据与文件名里只有指纹,从不记链接本身。
// 目录 0700、文件 0600,先写同目录的临时文件、刷到磁盘后再改名。

const (
	cacheDirMode  = 0o700
	cacheFileMode = 0o600
	metaFileName  = "meta.json"
	// cacheVersion 缓存格式版本;读到其他版本当作没有缓存(重新拉取一次)。
	cacheVersion = 2
)

// linkFingerprint 链接的 SHA-256 指纹(十六进制),用作缓存键与内容文件名。
func linkFingerprint(u string) string {
	sum := sha256.Sum256([]byte(u))
	return hex.EncodeToString(sum[:])
}

// cacheLink 一条链接的落盘状态。
type cacheLink struct {
	SHA256 string `json:"sha256"`
	OK     bool   `json:"ok"`
}

// cacheMeta 一条订阅的落盘状态。LastError 已去敏(只有链接序号与固定原因)。
type cacheMeta struct {
	Version int `json:"version"`
	// UpdatedAt 最近一次全部链接都成功的时刻。
	UpdatedAt time.Time `json:"updatedAt,omitzero"`
	// LastAttempt / FailCount 最近一次尝试的时刻与连续失败次数,重启后据此续算计划与退避。
	LastAttempt time.Time                  `json:"lastAttempt,omitzero"`
	FailCount   int                        `json:"failCount,omitzero"`
	Traffic     *model.SubscriptionTraffic `json:"traffic,omitempty"`
	// Usage 缺省表示没有记录:面板照常显示缓存里的用量,手机按未知处理,下一次成功拉取后写入。
	Usage     usageMark `json:"usage,omitempty"`
	LastError string    `json:"lastError,omitempty"`
	// Links 按链接顺序记指纹与最近一次是否成功。
	Links []cacheLink `json:"links,omitempty"`
}

// saveCache 写一条订阅的缓存:先写 meta.Links 里还没落盘的内容(content 按指纹给出),再写 meta.json,
// 最后删掉目录里其余的文件(已删除的链接、上次中断留下的临时文件)。
func saveCache(dir string, meta cacheMeta, content map[string]*linkData) error {
	if err := os.MkdirAll(dir, cacheDirMode); err != nil {
		return err
	}
	keep := map[string]bool{metaFileName: true}
	for _, l := range meta.Links {
		keep[l.SHA256] = true
		ld := content[l.SHA256]
		if ld == nil || ld.persisted.Load() {
			continue
		}
		if err := writeFileAtomic(filepath.Join(dir, l.SHA256), ld.body); err != nil {
			return err
		}
		ld.persisted.Store(true)
	}
	meta.Version = cacheVersion
	raw, err := json.Marshal(meta)
	if err != nil {
		return err
	}
	if err := writeFileAtomic(filepath.Join(dir, metaFileName), raw); err != nil {
		return err
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		return err
	}
	for _, e := range entries {
		if !keep[e.Name()] {
			_ = os.RemoveAll(filepath.Join(dir, e.Name()))
		}
	}
	return nil
}

// loadCache 读回一条订阅的状态与各链接内容(指纹 → 内容)。目录或 meta.json 不存在时返回 os.ErrNotExist。
func loadCache(dir string) (cacheMeta, map[string][]byte, error) {
	raw, err := os.ReadFile(filepath.Join(dir, metaFileName))
	if err != nil {
		return cacheMeta{}, nil, err
	}
	var meta cacheMeta
	if err := json.Unmarshal(raw, &meta); err != nil {
		return cacheMeta{}, nil, err
	}
	if meta.Version != cacheVersion {
		return cacheMeta{}, nil, fmt.Errorf("缓存格式版本 %d 不受支持", meta.Version)
	}
	bodies := make(map[string][]byte, len(meta.Links))
	for _, l := range meta.Links {
		if !validFingerprint(l.SHA256) {
			continue
		}
		if body, err := os.ReadFile(filepath.Join(dir, l.SHA256)); err == nil {
			bodies[l.SHA256] = body
		}
	}
	return meta, bodies, nil
}

// validFingerprint 只接受 64 位小写十六进制,免得元数据里的值被当成路径。
func validFingerprint(s string) bool {
	if len(s) != sha256.Size*2 {
		return false
	}
	for i := 0; i < len(s); i++ {
		if c := s[i]; !('0' <= c && c <= '9' || 'a' <= c && c <= 'f') {
			return false
		}
	}
	return true
}

// deleteCache 删除一条订阅的全部缓存(删除订阅、改成内联订阅时调用)。
func deleteCache(dir string) {
	_ = os.RemoveAll(dir)
}

// writeFileAtomic 先写同目录的临时文件(0600),刷到磁盘后再改名,避免断电或中断留下写了一半的文件。
func writeFileAtomic(path string, data []byte) error {
	tmp, err := os.CreateTemp(filepath.Dir(path), ".tmp-*")
	if err != nil {
		return err
	}
	name := tmp.Name()
	done := false
	defer func() {
		if !done {
			_ = os.Remove(name)
		}
	}()
	if err := tmp.Chmod(cacheFileMode); err != nil {
		tmp.Close()
		return err
	}
	if _, err := tmp.Write(data); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Sync(); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	if err := os.Rename(name, path); err != nil {
		return err
	}
	done = true
	return nil
}
