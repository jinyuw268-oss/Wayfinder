package main

import (
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"sort"
	"strings"
	"time"
)

// runModinfo 读模块缓存里某个版本的 .info 文件(cache/download/<模块>/@v/<版本>.info),
// 打印「版本时间(Unix 秒)\t上游提交」;模块代理没有给出上游提交时,第二项为 -。
func runModinfo(fs *flag.FlagSet, args []string) error {
	file := fs.String("file", "", ".info 文件")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if err := required("file", *file); err != nil {
		return err
	}
	var info struct {
		Version string
		Time    time.Time
		Origin  *struct{ Hash string }
	}
	data, err := os.ReadFile(*file)
	if err != nil {
		return err
	}
	if err := json.Unmarshal(data, &info); err != nil || info.Time.IsZero() {
		return fmt.Errorf("%s：读不出版本时间", *file)
	}
	origin := "-"
	if info.Origin != nil && commitRE.MatchString(info.Origin.Hash) {
		origin = info.Origin.Hash
	}
	fmt.Printf("%d\t%s\n", info.Time.Unix(), origin)
	return nil
}

// 随模块分发的说明文件(许可、版权、作者等)的名字前缀,与 go mod vendor 复制的一致,另加 LICENCE 拼法。
var metaPrefixes = []string{"AUTHORS", "CONTRIBUTORS", "COPYLEFT", "COPYING", "COPYRIGHT", "LEGAL", "LICENSE", "LICENCE", "NOTICE", "PATENTS"}

func isMetaFile(name string) bool {
	up := strings.ToUpper(name)
	for _, p := range metaPrefixes {
		if strings.HasPrefix(up, p) {
			return true
		}
	}
	return false
}

// runPruneModcache 让 Go 模块缓存只留离线重建内核所需的内容。-keep 文件每行是取自模块缓存的一个包:
// 「模块目录\t包目录[\t内嵌文件…]」(go list -deps 的 .Module.Dir、.Dir 与 .EmbedFiles)。保留这些包目录里
// 除 _test.go 以外的文件(不含子目录,与 go mod vendor 相同)、包的内嵌文件、模块根目录的 go.mod、从模块根目录到
// 包目录沿途各级目录里的许可与说明文件;cache/download 下只留各版本的 .mod、.info 与 .ziphash(构建时据此
// 核对 go.sum,用不到 .zip)。其余文件删除,删空的目录也删除。
// 标准输出打印「保留模块数 保留包数 删除文件数 删除字节数」。
func runPruneModcache(fs *flag.FlagSet, args []string) error {
	dir := fs.String("dir", "", "模块缓存目录（GOMODCACHE）")
	keepFile := fs.String("keep", "", "要保留的包清单")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if err := required("dir", *dir, "keep", *keepFile); err != nil {
		return err
	}
	root, err := filepath.Abs(*dir)
	if err != nil {
		return err
	}
	rel := func(p string) (string, error) {
		r, err := filepath.Rel(root, p)
		if err != nil || r == "." || r == ".." || strings.HasPrefix(r, ".."+string(filepath.Separator)) || filepath.IsAbs(r) {
			return "", fmt.Errorf("%s 不在 %s 里", p, root)
		}
		r = filepath.ToSlash(r)
		if r == "cache" || strings.HasPrefix(r, "cache/") {
			return "", fmt.Errorf("%s 在模块缓存的 cache/ 里", p)
		}
		return r, nil
	}
	data, err := os.ReadFile(*keepFile)
	if err != nil {
		return err
	}
	keep := map[string]bool{}
	mods := map[string]bool{}
	pkgs := 0
	for _, line := range strings.Split(strings.TrimSpace(string(data)), "\n") {
		if line == "" {
			continue
		}
		f := strings.Split(line, "\t")
		if len(f) < 2 {
			return fmt.Errorf("保留清单的行应为「模块目录\\t包目录[\\t内嵌文件…]」：%q", line)
		}
		modRel, err := rel(f[0])
		if err != nil {
			return err
		}
		pkgRel, err := rel(f[1])
		if err != nil {
			return err
		}
		if pkgRel != modRel && !strings.HasPrefix(pkgRel, modRel+"/") {
			return fmt.Errorf("包目录 %s 不在模块目录 %s 里", f[1], f[0])
		}
		mods[modRel] = true
		pkgs++
		entries, err := os.ReadDir(f[1])
		if err != nil {
			return err
		}
		for _, e := range entries {
			if e.Type().IsRegular() && !strings.HasSuffix(e.Name(), "_test.go") {
				keep[pkgRel+"/"+e.Name()] = true
			}
		}
		for _, emb := range f[2:] {
			p := path.Clean(pkgRel + "/" + filepath.ToSlash(emb))
			if !strings.HasPrefix(p, modRel+"/") {
				return fmt.Errorf("包 %s 的内嵌文件 %s 不在模块目录里", f[1], emb)
			}
			keep[p] = true
		}
		keep[modRel+"/go.mod"] = true
		for d := pkgRel; ; d = path.Dir(d) {
			entries, err := os.ReadDir(filepath.Join(root, filepath.FromSlash(d)))
			if err != nil {
				return err
			}
			for _, e := range entries {
				if e.Type().IsRegular() && isMetaFile(e.Name()) {
					keep[d+"/"+e.Name()] = true
				}
			}
			if d == modRel {
				break
			}
		}
	}
	if pkgs == 0 {
		return errors.New("保留清单是空的")
	}
	files, err := listFiles(root)
	if err != nil {
		return err
	}
	var removed, removedBytes int64
	for _, f := range files {
		if keep[f.Path] || keepCacheFile(f.Path) {
			continue
		}
		if err := os.Remove(filepath.Join(root, filepath.FromSlash(f.Path))); err != nil {
			return err
		}
		removed++
		removedBytes += f.Size
	}
	if err := removeEmptyDirs(root); err != nil {
		return err
	}
	fmt.Printf("%d %d %d %d\n", len(mods), pkgs, removed, removedBytes)
	return nil
}

// keepCacheFile cache/download/<模块>/@v/ 下的 .mod、.info 与 .ziphash。
func keepCacheFile(p string) bool {
	dir, name := path.Split(p)
	if !strings.HasPrefix(dir, "cache/download/") || !strings.HasSuffix(dir, "/@v/") {
		return false
	}
	return strings.HasSuffix(name, ".mod") || strings.HasSuffix(name, ".info") || strings.HasSuffix(name, ".ziphash")
}

func removeEmptyDirs(root string) error {
	var dirs []string
	err := filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
		if err == nil && d.IsDir() && p != root {
			dirs = append(dirs, p)
		}
		return err
	})
	if err != nil {
		return err
	}
	sort.Slice(dirs, func(i, j int) bool { return len(dirs[i]) > len(dirs[j]) })
	for _, d := range dirs {
		if entries, err := os.ReadDir(d); err == nil && len(entries) == 0 {
			if err := os.Remove(d); err != nil {
				return err
			}
		}
	}
	return nil
}
