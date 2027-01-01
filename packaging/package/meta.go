package main

import (
	"bytes"
	"errors"
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"
)

const (
	manifestName = "manifest.json"
	sumsName     = "SHA256SUMS"
	builtAtFmt   = "2006-01-02T15:04:05Z"
)

// kernelModule 内核源码取用的一个上游模块:路径、版本与 go.sum 格式的 h1 校验值。
type kernelModule struct {
	Path    string `json:"path"`
	Version string `json:"version"`
	Sum     string `json:"sum"`
}

// kernelFiles 一组内核输入文件(kernel/patches/ 或 kernel/overlay/ 下)的摘要:文件数,以及按相对路径的字节序
// 排列的「文件 SHA-256  相对路径\n」各行(即 sha256sum 的输出)整体的 SHA-256。
type kernelFiles struct {
	Files  int    `json:"files"`
	SHA256 string `json:"sha256"`
}

// kernelMeta 即 manifest.json 的 kernel 对象。Upstream 的第一项是主模块,其后是打过补丁的依赖模块。
type kernelMeta struct {
	Version  string         `json:"version"`
	Upstream []kernelModule `json:"upstream"`
	Go       string         `json:"go"`
	Tags     string         `json:"tags"`
	Patches  kernelFiles    `json:"patches"`
	Overlay  kernelFiles    `json:"overlay"`
	Source   string         `json:"source"`
}

// manifest 包描述;字段顺序即 manifest.json 的字段顺序。
type manifest struct {
	Schema         int        `json:"schema"`
	Name           string     `json:"name"`
	Version        string     `json:"version"`
	BuildCode      int64      `json:"buildCode"`
	Commit         string     `json:"commit"`
	Dirty          bool       `json:"dirty"`
	Arch           string     `json:"arch"`
	BuiltAt        string     `json:"builtAt"`
	MinOpenWrt     string     `json:"minOpenWrt"`
	InstalledBytes int64      `json:"installedBytes"`
	Kernel         kernelMeta `json:"kernel"`
}

func (k *kernelMeta) validate() []string {
	var p []string
	if !kernelVersionRE.MatchString(k.Version) {
		p = append(p, fmt.Sprintf("kernel.version %q 不是 Wayfinder 内核的版本串（<上游版本>-wayfinder.<修订号>，修订号至少为 1）", k.Version))
	}
	if len(k.Upstream) == 0 {
		p = append(p, "kernel.upstream 是空的")
	}
	for _, m := range k.Upstream {
		if m.Path == "" || !strings.HasPrefix(m.Version, "v") || !strings.HasPrefix(m.Sum, "h1:") {
			p = append(p, fmt.Sprintf("kernel.upstream 项 %q 不合法", m.Path+"@"+m.Version))
		}
	}
	if !strings.HasPrefix(k.Go, "go") {
		p = append(p, fmt.Sprintf("kernel.go %q 不合法", k.Go))
	}
	if k.Tags == "" || strings.ContainsAny(k.Tags, " \t") {
		p = append(p, fmt.Sprintf("kernel.tags %q 不合法", k.Tags))
	}
	for _, f := range []struct {
		name string
		v    kernelFiles
	}{{"patches", k.Patches}, {"overlay", k.Overlay}} {
		if f.v.Files < 1 || !sha256RE.MatchString(f.v.SHA256) {
			p = append(p, fmt.Sprintf("kernel.%s 应有至少一个文件与 SHA-256 摘要", f.name))
		}
	}
	if want := "wayfinder-kernel-src-" + k.Version + ".tar.gz"; k.Source != want {
		p = append(p, fmt.Sprintf("kernel.source 应为 %s，实为 %q", want, k.Source))
	}
	return p
}

func (m *manifest) validate() error {
	var p []string
	if m.Schema != 1 {
		p = append(p, fmt.Sprintf("schema 应为 1，实为 %d", m.Schema))
	}
	if m.Name != "wayfinder" {
		p = append(p, fmt.Sprintf("name 应为 wayfinder，实为 %q", m.Name))
	}
	if !versionRE.MatchString(m.Version) {
		p = append(p, fmt.Sprintf("version %q 只能含 [0-9A-Za-z.+-]", m.Version))
	}
	if m.BuildCode <= 0 {
		p = append(p, fmt.Sprintf("buildCode 应为正整数，实为 %d", m.BuildCode))
	}
	if !commitRE.MatchString(m.Commit) {
		p = append(p, fmt.Sprintf("commit %q 不是十六进制提交号", m.Commit))
	}
	if m.Arch != "x86_64" {
		p = append(p, fmt.Sprintf("arch 应为 x86_64，实为 %q", m.Arch))
	}
	if _, err := time.Parse(builtAtFmt, m.BuiltAt); err != nil {
		p = append(p, fmt.Sprintf("builtAt %q 不是 UTC 时间（%s）", m.BuiltAt, builtAtFmt))
	}
	if m.MinOpenWrt == "" {
		p = append(p, "minOpenWrt 缺失")
	}
	if m.InstalledBytes <= 0 {
		p = append(p, "installedBytes 应为正整数")
	}
	p = append(p, m.Kernel.validate()...)
	if len(p) > 0 {
		return errors.New(strings.Join(p, "；"))
	}
	return nil
}

// 包内布局:顶层只有这些项,bin/ 与 share/ 只有这些文件。
var (
	topLevel   = map[string]bool{"bin": true, "files": true, "share": true, "install.sh": true, manifestName: true, sumsName: true}
	binFiles   = []string{"bin/kernel", "bin/wayfinder"}
	shareFiles = []string{
		"share/phone-owner.tar.gz",
		"share/licenses/KERNEL-SOURCE.md",
		"share/licenses/LICENSE",
		"share/licenses/THIRD_PARTY_GO.md",
		"share/licenses/THIRD_PARTY_KERNEL.md",
		"share/licenses/THIRD_PARTY_WEB.md",
	}
)

// checkLayout 核对包目录的文件清单;withMeta 表示 manifest.json 与 SHA256SUMS 应已存在。
func checkLayout(files []relFile, withMeta bool) error {
	have := map[string]bool{}
	var p []string
	for _, f := range files {
		have[f.Path] = true
		top, _, _ := strings.Cut(f.Path, "/")
		switch {
		case !topLevel[top]:
			p = append(p, f.Path+"：不在包内布局里")
		case top == "bin" && !contains(binFiles, f.Path):
			p = append(p, f.Path+":bin/ 只放 wayfinder 与 kernel")
		case top == "share" && !contains(shareFiles, f.Path):
			p = append(p, f.Path+":share/ 只放管理组件与 licenses/ 下的许可文件")
		case !withMeta && (f.Path == manifestName || f.Path == sumsName):
			p = append(p, f.Path+"：已存在")
		}
	}
	need := append(append([]string{"install.sh"}, binFiles...), shareFiles...)
	if withMeta {
		need = append(need, manifestName, sumsName)
	}
	for _, n := range need {
		if !have[n] {
			p = append(p, n+"：缺失")
		}
	}
	if len(p) > 0 {
		return errors.New(strings.Join(p, "；"))
	}
	return nil
}

func contains(list []string, s string) bool {
	for _, v := range list {
		if v == s {
			return true
		}
	}
	return false
}

func runMeta(fs *flag.FlagSet, args []string) error {
	dir := fs.String("dir", "", "包目录（顶层目录本身）")
	version := fs.String("version", "", "manifest.version")
	buildCode := fs.Int64("build-code", 0, "manifest.buildCode")
	commit := fs.String("commit", "", "manifest.commit（12 位提交号）")
	dirty := fs.Bool("dirty", false, "manifest.dirty")
	builtAt := fs.String("built-at", "", "manifest.builtAt(UTC)")
	minOpenWrt := fs.String("min-openwrt", "24.10", "manifest.minOpenWrt")
	kinfo := fs.String("kernel-info", "", "内核输出目录里的 kernel-info.json")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if err := required("dir", *dir, "version", *version, "commit", *commit, "built-at", *builtAt, "kernel-info", *kinfo); err != nil {
		return err
	}
	var ki kernelInfo
	if err := readJSONFile(*kinfo, &ki); err != nil {
		return err
	}
	files, err := listFiles(*dir)
	if err != nil {
		return err
	}
	if err := checkLayout(files, false); err != nil {
		return err
	}
	m := manifest{
		Schema: 1, Name: "wayfinder", Version: *version, BuildCode: *buildCode, Commit: *commit, Dirty: *dirty,
		Arch: "x86_64", BuiltAt: *builtAt, MinOpenWrt: *minOpenWrt, InstalledBytes: 1, Kernel: ki.kernelMeta,
	}
	if err := m.validate(); err != nil {
		return err
	}

	// installedBytes 含 manifest.json 与 SHA256SUMS 自身:SHA256SUMS 每行长度固定(64 位哈希 + 两个空格 + 路径 + 换行),
	// manifest.json 的长度随 installedBytes 的位数变化,迭代到不动点。
	paths := []string{manifestName}
	var base int64
	for _, f := range files {
		if strings.ContainsAny(f.Path, "\\\n\r") {
			return fmt.Errorf("%q：文件名不能含反斜杠或换行（SHA256SUMS 的格式不允许）", f.Path)
		}
		paths = append(paths, f.Path)
		base += f.Size
	}
	for _, p := range paths {
		base += int64(64 + 2 + len(p) + 1)
	}
	var data []byte
	for i := 0; ; i++ {
		if data, err = encodeJSON(m); err != nil {
			return err
		}
		total := base + int64(len(data))
		if total == m.InstalledBytes {
			break
		}
		if i > 8 {
			return errors.New("installedBytes 无法收敛")
		}
		m.InstalledBytes = total
	}
	if err := os.WriteFile(filepath.Join(*dir, manifestName), data, 0o644); err != nil {
		return err
	}

	sort.Strings(paths)
	var sums bytes.Buffer
	for _, p := range paths {
		h, err := fileSHA256(filepath.Join(*dir, filepath.FromSlash(p)))
		if err != nil {
			return err
		}
		fmt.Fprintf(&sums, "%s  %s\n", h, p)
	}
	if err := os.WriteFile(filepath.Join(*dir, sumsName), sums.Bytes(), 0o644); err != nil {
		return err
	}
	fmt.Printf("manifest.json 与 SHA256SUMS 已写出：%d 个文件，installedBytes=%d\n", len(paths)+1, m.InstalledBytes)
	return nil
}

func runCheck(fs *flag.FlagSet, args []string) error {
	dir := fs.String("dir", "", "解开的包目录（顶层目录本身）")
	version := fs.String("version", "", "期望的 version（可选）")
	kinfo := fs.String("kernel-info", "", "期望与之一致的 kernel-info.json（可选）")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if err := required("dir", *dir); err != nil {
		return err
	}
	data, err := os.ReadFile(filepath.Join(*dir, manifestName))
	if err != nil {
		return err
	}
	var m manifest
	if err := decodeStrict(data, &m); err != nil {
		return fmt.Errorf("manifest.json 读不出：%w", err)
	}
	if canon, err := encodeJSON(m); err != nil || !bytes.Equal(canon, data) {
		return errors.New("manifest.json 不是规范格式（字段顺序、两空格缩进、末尾换行）")
	}
	if err := m.validate(); err != nil {
		return err
	}
	if *version != "" && m.Version != *version {
		return fmt.Errorf("version 是 %q，期望 %q", m.Version, *version)
	}
	if want := filepath.Base(filepath.Clean(*dir)); want != "wayfinder-"+m.Version+"-linux-amd64" {
		return fmt.Errorf("顶层目录 %s 与 version %s 不符", want, m.Version)
	}
	if *kinfo != "" {
		var ki kernelInfo
		if err := readJSONFile(*kinfo, &ki); err != nil {
			return err
		}
		a, _ := encodeJSON(ki.kernelMeta)
		b, _ := encodeJSON(m.Kernel)
		if !bytes.Equal(a, b) {
			return errors.New("manifest.kernel 与 kernel-info.json 不一致")
		}
		h, err := fileSHA256(filepath.Join(*dir, "bin", "kernel"))
		if err != nil {
			return err
		}
		if h != ki.BinarySHA256 {
			return fmt.Errorf("bin/kernel 的 SHA-256 是 %s，kernel-info.json 记录的是 %s", h, ki.BinarySHA256)
		}
	}
	files, err := listFiles(*dir)
	if err != nil {
		return err
	}
	if err := checkLayout(files, true); err != nil {
		return err
	}
	var total int64
	for _, f := range files {
		total += f.Size
	}
	if total != m.InstalledBytes {
		return fmt.Errorf("installedBytes 是 %d，包内文件实为 %d 字节", m.InstalledBytes, total)
	}
	fmt.Printf("manifest 核对通过：version=%s buildCode=%d commit=%s dirty=%t kernel=%s installedBytes=%d\n",
		m.Version, m.BuildCode, m.Commit, m.Dirty, m.Kernel.Version, m.InstalledBytes)
	return nil
}
