package sharelink

import (
	"context"
	"encoding/json"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"sync"
	"time"

	"wayfinder/internal/ports"
)

// flushEvery 访问统计的落盘周期:每个周期至多写一次,没有变化就不写。
var flushEvery = 30 * time.Second

// statsRelPath 统计文件相对数据目录的位置。
var statsRelPath = filepath.Join("sharelinks", "stats.json")

// accessStat 一条分享的访问统计。
type accessStat struct {
	Count  int       `json:"count"`
	LastAt time.Time `json:"lastAt"`
}

// statsFile 统计文件的内容:分享 id → 统计。
type statsFile struct {
	Links map[string]accessStat `json:"links"`
}

// statsStore 访问统计:先记在内存,由模块定时落盘。path 为空(模块未启动)时只记内存。
type statsStore struct {
	mu    sync.Mutex
	path  string
	links map[string]accessStat
	dirty bool
	// writeMu 让落盘串行,后写的总是更新的快照。
	writeMu sync.Mutex
}

func newStatsStore() *statsStore {
	return &statsStore{links: map[string]accessStat{}}
}

func (st *statsStore) record(id string, at time.Time) {
	st.mu.Lock()
	defer st.mu.Unlock()
	a := st.links[id]
	a.Count++
	a.LastAt = at.UTC()
	st.links[id] = a
	st.dirty = true
}

func (st *statsStore) get(id string) (accessStat, bool) {
	st.mu.Lock()
	defer st.mu.Unlock()
	a, ok := st.links[id]
	return a, ok
}

func (st *statsStore) remove(id string) {
	st.mu.Lock()
	defer st.mu.Unlock()
	if _, ok := st.links[id]; ok {
		delete(st.links, id)
		st.dirty = true
	}
}

// open 指定统计文件并读入已有内容;文件不存在时从零开始。
func (st *statsStore) open(path string) error {
	data, err := os.ReadFile(path)
	st.mu.Lock()
	defer st.mu.Unlock()
	st.path = path
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	var f statsFile
	if err := json.Unmarshal(data, &f); err != nil {
		return err
	}
	if f.Links != nil {
		st.links = f.Links
	}
	return nil
}

// flush 有变化时把统计写进文件;写失败时保留变化标记,下个周期再试。
func (st *statsStore) flush() error {
	st.writeMu.Lock()
	defer st.writeMu.Unlock()
	st.mu.Lock()
	if st.path == "" || !st.dirty {
		st.mu.Unlock()
		return nil
	}
	path := st.path
	data, err := json.Marshal(statsFile{Links: st.links})
	st.dirty = false
	st.mu.Unlock()
	if err == nil {
		err = writeFileAtomic(path, data)
	}
	if err != nil {
		st.mu.Lock()
		st.dirty = true
		st.mu.Unlock()
	}
	return err
}

// writeFileAtomic 目录 0700、文件 0600(os.CreateTemp 的权限),先写临时文件再改名。
func writeFileAtomic(path string, data []byte) error {
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	f, err := os.CreateTemp(dir, ".stats-*.tmp")
	if err != nil {
		return err
	}
	tmp := f.Name()
	_, err = f.Write(data)
	if err == nil {
		err = f.Sync()
	}
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err == nil {
		err = os.Rename(tmp, path)
	}
	if err != nil {
		_ = os.Remove(tmp)
	}
	return err
}

// 模块 "sharelink":Start 读入统计文件并定时落盘,Stop 停下定时器并落盘。
var (
	moduleMu   sync.Mutex
	moduleStop func(ctx context.Context) error
)

func startModule(ctx context.Context, env *ports.Env) error {
	s := current.Load()
	if err := s.stats.open(filepath.Join(env.Paths.DataDir, statsRelPath)); err != nil {
		env.Logger.Warn("share link stats unreadable, counting from zero", "err", err)
	}
	loop, cancel := context.WithCancel(ctx)
	done := make(chan struct{})
	go func() {
		defer close(done)
		tick := time.NewTicker(flushEvery)
		defer tick.Stop()
		for {
			select {
			case <-loop.Done():
				return
			case <-tick.C:
				if err := s.stats.flush(); err != nil {
					env.Logger.Warn("share link stats not saved", "err", err)
				}
			}
		}
	}()
	moduleMu.Lock()
	moduleStop = func(ctx context.Context) error {
		cancel()
		select {
		case <-done:
		case <-ctx.Done():
			return ctx.Err()
		}
		return s.stats.flush()
	}
	moduleMu.Unlock()
	return nil
}

func stopModule(ctx context.Context) error {
	moduleMu.Lock()
	stop := moduleStop
	moduleStop = nil
	moduleMu.Unlock()
	if stop == nil {
		return nil
	}
	return stop(ctx)
}
