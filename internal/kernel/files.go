package kernel

import (
	"bytes"
	"os"
	"path/filepath"

	"wayfinder/internal/kconfig"
	"wayfinder/internal/model"
)

// 内核工作目录(ports.Paths.KernelDir,权限 0700)里由面板写的文件,权限一律 0600。
const (
	fileRunning  = "config.json"          // 运行中的进程所用的配置
	fileNext     = "config.next.json"     // 候选配置,check 通过后改名为 config.json
	fileFallback = "config.fallback.json" // 直连兜底配置
	fileCaps     = "capabilities.json"    // 按内核文件指纹缓存的能力集
	fileProbe    = "probe.json"           // 能力探测用的临时配置
)

// ensureKernelDir 建好内核工作目录并收紧权限。
func ensureKernelDir(dir string) error {
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	return os.Chmod(dir, 0o700)
}

// writeFileAtomic 先写同目录下的临时文件再改名,读到的总是完整内容;权限 0600。
func writeFileAtomic(path string, data []byte) error {
	dir := filepath.Dir(path)
	if err := ensureKernelDir(dir); err != nil {
		return err
	}
	f, err := os.CreateTemp(dir, "."+filepath.Base(path)+".*")
	if err != nil {
		return err
	}
	tmp := f.Name()
	done := false
	defer func() {
		if !done {
			_ = f.Close()
			_ = os.Remove(tmp)
		}
	}()
	if err := f.Chmod(0o600); err != nil {
		return err
	}
	if _, err := f.Write(data); err != nil {
		return err
	}
	if err := f.Sync(); err != nil {
		return err
	}
	if err := f.Close(); err != nil {
		return err
	}
	if err := os.Rename(tmp, path); err != nil {
		return err
	}
	done = true
	return nil
}

// writeLocalFiles 写出配置引用的本地文件(kconfig.File,如本地规则集),权限 0600。内容与现有文件相同的不写,免得内核
// 无谓地重新加载;其余先写同目录的临时文件再改名,内核读到的总是完整的文件。只接受内核工作目录里的路径。
func (m *Manager) writeLocalFiles(files []kconfig.File) *model.Error {
	for _, f := range files {
		rel, err := filepath.Rel(m.paths.KernelDir, f.Path)
		if err != nil || !filepath.IsAbs(f.Path) || !filepath.IsLocal(rel) {
			return model.Errorf(model.CodeInternal, "配置引用的本地文件不在内核工作目录里：%s", f.Path)
		}
		if old, err := os.ReadFile(f.Path); err == nil && bytes.Equal(old, f.Content) {
			continue
		}
		if err := writeFileAtomic(f.Path, f.Content); err != nil {
			return model.Errorf(model.CodeInternal, "无法写入 %s：%s", rel, clipReason(err.Error(), 200))
		}
	}
	return nil
}

// cacheFileGlob 换过 FakeIP 地址段后留下的内核缓存文件(文件名由 internal/kconfig 按地址段取)。
const cacheFileGlob = "cache-fakeip-*.db"

// pruneCacheFiles 正常配置起来后,删掉内核工作目录里不再使用的 FakeIP 缓存文件;inUse 为空(没开缓存文件)时不动。
func (m *Manager) pruneCacheFiles(inUse string) {
	if inUse == "" {
		return
	}
	keep, err := filepath.Abs(inUse)
	if err != nil {
		return
	}
	stale, _ := filepath.Glob(filepath.Join(m.paths.KernelDir, cacheFileGlob))
	for _, p := range stale {
		if abs, err := filepath.Abs(p); err != nil || abs == keep {
			continue
		}
		if err := os.Remove(p); err != nil {
			m.log.Warn("stale kernel cache file not removed", "file", filepath.Base(p), "err", err)
			continue
		}
		m.log.Info("stale kernel cache file removed", "file", filepath.Base(p))
	}
}
