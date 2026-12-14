package main

import (
	"bufio"
	"bytes"
	"crypto/sha256"
	"debug/buildinfo"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"maps"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"sort"
	"strings"
	"unicode"
)

// kernelInputFiles 构建内核用到的脚本、版本文件与许可登记表(相对仓库根目录):改了任何一个,沿用的内核输出目录即失效。
var kernelInputFiles = []string{"kernel/build.sh", "kernel/versions.conf", "packaging/kernel/build.sh", "packaging/kernel/licenses.txt"}

// kernelInfo 内核输出目录里的 kernel-info.json:manifest 的 kernel 对象,另加 BUILD-INFO.txt 的 modified(修改声明的
// 日期)与核对用的几项(内核二进制与源码包的 SHA-256,kernelInputFiles 各文件的 SHA-256)。
type kernelInfo struct {
	kernelMeta
	Modified     string            `json:"modified"`
	BinarySHA256 string            `json:"binarySha256"`
	SourceSHA256 string            `json:"sourceSha256"`
	Inputs       map[string]string `json:"inputs"`
}

func (ki *kernelInfo) validate() error {
	p := ki.kernelMeta.validate()
	if !modifiedRE.MatchString(ki.Modified) {
		p = append(p, fmt.Sprintf("modified %q 不是年月（YYYY-MM）", ki.Modified))
	}
	for _, kv := range [][2]string{{"binarySha256", ki.BinarySHA256}, {"sourceSha256", ki.SourceSHA256}} {
		if !sha256RE.MatchString(kv[1]) {
			p = append(p, kv[0]+" 不是 SHA-256")
		}
	}
	if len(ki.Inputs) != len(kernelInputFiles) {
		p = append(p, fmt.Sprintf("inputs 应恰好记 %s", strings.Join(kernelInputFiles, "、")))
	}
	for _, n := range kernelInputFiles {
		if !sha256RE.MatchString(ki.Inputs[n]) {
			p = append(p, fmt.Sprintf("inputs[%q] 不是 SHA-256", n))
		}
	}
	if len(p) > 0 {
		return errors.New(strings.Join(p, "；"))
	}
	return nil
}

func inputHashes(repo string) (map[string]string, error) {
	out := map[string]string{}
	for _, n := range kernelInputFiles {
		h, err := fileSHA256(filepath.Join(repo, filepath.FromSlash(n)))
		if err != nil {
			return nil, err
		}
		out[n] = h
	}
	return out, nil
}

// runKernelInfo 按内核输出目录里 kernel/build.sh 写的 BUILD-INFO.txt、内核与源码包写 kernel-info.json。
func runKernelInfo(fs *flag.FlagSet, args []string) error {
	dir := fs.String("dir", "", "内核输出目录（kernel、BUILD-INFO.txt 与源码包已在其中）")
	repo := fs.String("repo", "", "仓库根目录")
	source := fs.String("source", "", "源码包文件名")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if err := required("dir", *dir, "repo", *repo, "source", *source); err != nil {
		return err
	}
	bi, err := readKernelBuildInfo(filepath.Join(*dir, "BUILD-INFO.txt"))
	if err != nil {
		return err
	}
	ki := kernelInfo{kernelMeta: kernelMeta{Version: bi.Version, Upstream: bi.Modules, Go: bi.Go, Tags: bi.Tags,
		Patches: digestFiles(bi.Patches), Overlay: digestFiles(bi.Overlay), Source: *source}, Modified: bi.Modified}
	if ki.BinarySHA256, err = fileSHA256(filepath.Join(*dir, "kernel")); err != nil {
		return err
	}
	if ki.SourceSHA256, err = fileSHA256(filepath.Join(*dir, *source)); err != nil {
		return err
	}
	if ki.Inputs, err = inputHashes(*repo); err != nil {
		return err
	}
	if err := ki.validate(); err != nil {
		return err
	}
	return writeJSONFile(filepath.Join(*dir, "kernel-info.json"), ki)
}

// runKernelCheck 核对内核输出目录:文件齐全;内核、源码包与 kernel-info.json、BUILD-INFO.txt 一致;它正是由仓库里
// 当前的内核构建输入(kernel/versions.conf、面板 go.sum 里上游主模块的校验值、kernel/patches/、kernel/overlay/、
// 构建脚本与许可登记表)构建的;内核二进制由要求的工具链、构建标签构建,打过补丁的依赖模块确实替换进去了。
// 通过时在标准输出打印三行:内核版本、源码包文件名、内核的 Go 工具链。
func runKernelCheck(fs *flag.FlagSet, args []string) error {
	dir := fs.String("dir", "", "内核输出目录")
	repo := fs.String("repo", "", "仓库根目录")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if err := required("dir", *dir, "repo", *repo); err != nil {
		return err
	}
	var ki kernelInfo
	if err := readJSONFile(filepath.Join(*dir, "kernel-info.json"), &ki); err != nil {
		return err
	}
	if err := ki.validate(); err != nil {
		return err
	}
	var p []string
	for _, n := range []string{"kernel", "BUILD-INFO.txt", "THIRD_PARTY_KERNEL.md", "KERNEL-SOURCE.md", ki.Source, ki.Source + ".sha256"} {
		if st, err := os.Stat(filepath.Join(*dir, n)); err != nil || !st.Mode().IsRegular() {
			p = append(p, n+"：缺失")
		}
	}
	if len(p) > 0 {
		return errors.New(strings.Join(p, "；"))
	}
	bin := filepath.Join(*dir, "kernel")
	if h, err := fileSHA256(bin); err != nil || h != ki.BinarySHA256 {
		p = append(p, fmt.Sprintf("kernel 的 SHA-256（%s）与 kernel-info.json 不符", h))
	}
	if h, err := fileSHA256(filepath.Join(*dir, ki.Source)); err != nil || h != ki.SourceSHA256 {
		p = append(p, fmt.Sprintf("%s 的 SHA-256（%s）与 kernel-info.json 不符", ki.Source, h))
	}
	if data, err := os.ReadFile(filepath.Join(*dir, ki.Source+".sha256")); err != nil || string(data) != ki.SourceSHA256+"  "+ki.Source+"\n" {
		p = append(p, ki.Source+".sha256 的内容不对")
	}

	bi, err := readKernelBuildInfo(filepath.Join(*dir, "BUILD-INFO.txt"))
	if err != nil {
		return err
	}
	same := func(a, b any) bool {
		x, _ := encodeJSON(a)
		y, _ := encodeJSON(b)
		return bytes.Equal(x, y)
	}
	if bi.Version != ki.Version || bi.Modified != ki.Modified || bi.Go != ki.Go || bi.Tags != ki.Tags || bi.BinarySHA256 != ki.BinarySHA256 ||
		!same(bi.Modules, ki.Upstream) || digestFiles(bi.Patches) != ki.Patches || digestFiles(bi.Overlay) != ki.Overlay {
		p = append(p, "BUILD-INFO.txt 与 kernel-info.json 不一致")
	}

	in, err := loadKernelInputs(*repo)
	if err != nil {
		return err
	}
	if ki.Version != in.Version {
		p = append(p, fmt.Sprintf("内核版本是 %s，按 kernel/versions.conf 应为 %s", ki.Version, in.Version))
	}
	if ki.Modified != in.Modified {
		p = append(p, fmt.Sprintf("修改声明的日期是 %s，按 kernel/versions.conf 的 KERNEL_MODIFIED 应为 %s", ki.Modified, in.Modified))
	}
	if ki.Go != in.Go || ki.Tags != in.Tags {
		p = append(p, fmt.Sprintf("工具链或构建标签（%s，%s）与 kernel/versions.conf（%s，%s）不同", ki.Go, ki.Tags, in.Go, in.Tags))
	}
	if len(ki.Upstream) != len(in.Modules) || !same(bi.Dirs, in.Dirs) {
		p = append(p, "上游模块与 kernel/versions.conf 列出的不同")
	} else {
		if ki.Upstream[0] != in.Modules[0] {
			p = append(p, fmt.Sprintf("上游主模块是 %s %s %s，按 kernel/versions.conf 与面板 go.sum 应为 %s %s %s",
				ki.Upstream[0].Path, ki.Upstream[0].Version, ki.Upstream[0].Sum, in.Modules[0].Path, in.Modules[0].Version, in.Modules[0].Sum))
		}
		for i := 1; i < len(in.Modules); i++ {
			if ki.Upstream[i].Path != in.Modules[i].Path {
				p = append(p, fmt.Sprintf("第 %d 个上游模块是 %s，按 kernel/versions.conf 应为 %s", i+1, ki.Upstream[i].Path, in.Modules[i].Path))
			}
		}
	}
	if digestFiles(in.Patches) != ki.Patches || !same(in.Patches, bi.Patches) {
		p = append(p, "kernel/patches/ 与构建这个内核时的不同")
	}
	if digestFiles(in.Overlay) != ki.Overlay || !same(in.Overlay, bi.Overlay) {
		p = append(p, "kernel/overlay/ 与构建这个内核时的不同")
	}
	hashes, err := inputHashes(*repo)
	if err != nil {
		return err
	}
	for _, n := range kernelInputFiles {
		if hashes[n] != ki.Inputs[n] {
			p = append(p, n+" 已改动，与构建这个内核时的不同")
		}
	}
	// 许可登记表已按哈希钉住;允许清单可能在构建之后收窄,沿用时再核对一遍。
	allowed, err := readAllowedLicenses(filepath.Join(*repo, "provenance", "components.json"))
	if err != nil {
		return err
	}
	table, err := readLicenseTable(filepath.Join(*repo, "packaging", "kernel", "licenses.txt"))
	if err != nil {
		return err
	}
	for _, mod := range slices.Sorted(maps.Keys(table)) {
		if !licenseAllowed(table[mod].license, allowed) {
			p = append(p, fmt.Sprintf("%s 的许可 %s 不在允许清单（provenance/components.json 的 allowedLicenses）里", mod, table[mod].license))
		}
	}
	p = append(p, checkKernelBinary(bin, &ki)...)
	if len(p) > 0 {
		return errors.New(strings.Join(p, "；"))
	}
	fmt.Println(ki.Version)
	fmt.Println(ki.Source)
	fmt.Println(ki.Go)
	return nil
}

// checkKernelBinary 按内核二进制内嵌的构建信息核对:工具链、主模块、构建标签,以及打过补丁的依赖模块
// (Upstream 第二项起)确实以本地目录替换进来、替换前的版本与记录的相同。
func checkKernelBinary(bin string, ki *kernelInfo) []string {
	bi, err := buildinfo.ReadFile(bin)
	if err != nil {
		return []string{fmt.Sprintf("kernel：读不出 Go 构建信息（%v）", err)}
	}
	var p []string
	if bi.GoVersion != ki.Go {
		p = append(p, fmt.Sprintf("kernel 由 %s 构建，应为 %s", bi.GoVersion, ki.Go))
	}
	if bi.Main.Path != ki.Upstream[0].Path {
		p = append(p, fmt.Sprintf("kernel 的主模块是 %s，应为 %s", bi.Main.Path, ki.Upstream[0].Path))
	}
	tags := ""
	for _, s := range bi.Settings {
		if s.Key == "-tags" {
			tags = s.Value
		}
	}
	if tags != ki.Tags {
		p = append(p, fmt.Sprintf("kernel 的构建标签是 %q，应为 %q", tags, ki.Tags))
	}
	for _, m := range ki.Upstream[1:] {
		ok := false
		for _, d := range bi.Deps {
			if d.Path == m.Path && d.Version == m.Version && d.Replace != nil && strings.HasPrefix(d.Replace.Path, "../") {
				ok = true
			}
		}
		if !ok {
			p = append(p, fmt.Sprintf("kernel 里的 %s %s 不是打过补丁的本地副本", m.Path, m.Version))
		}
	}
	return p
}

// modificationsName kernel/build.sh 在每个打过补丁的模块根目录写的修改清单。
const modificationsName = "WAYFINDER-MODIFICATIONS.md"

// modificationNotice kernel/build.sh(mark_modified)写在被补丁改过的上游文件第一行的修改声明:修改日期与改动这个文件的
// 补丁(按打补丁的顺序,不带 .patch)。写法要与 kernel/build.sh 一起改。
func modificationNotice(modified string, patches []string) string {
	return "// 本文件经 Wayfinder 修改(" + modified + "):" + strings.Join(patches, "、") + ";各补丁的说明见本模块根目录的 " +
		modificationsName + "。"
}

// moduleNotices 一个打过补丁的模块:模块目录名与被补丁改过的上游文件数。
type moduleNotices struct {
	Dir   string
	Files int
}

// checkModificationNotices 核对解开的内核源码包(dir 是它的顶层目录)里 kernel/build.sh 写的修改声明(GPL-3.0 第 5 条
// a 款、Apache-2.0 第 4 条 b 款)。按包里的 BUILD-INFO.txt 与 kernel/patches/:每个被补丁改过的上游文件
// (src/<模块目录>/<路径>)第一行是修改声明,日期即 BUILD-INFO.txt 的 modified;每个打过补丁的模块根目录有
// WAYFINDER-MODIFICATIONS.md,写着同一个修改日期,列出该模块的每个补丁与新增文件。补丁要与 BUILD-INFO.txt 记录的
// SHA-256 相同。返回每个打过补丁的模块,按 BUILD-INFO.txt 的模块顺序。
func checkModificationNotices(dir string) ([]moduleNotices, error) {
	bi, err := readKernelBuildInfo(filepath.Join(dir, "BUILD-INFO.txt"))
	if err != nil {
		return nil, err
	}
	var p []string
	for _, f := range bi.Patches {
		if d, _, _ := strings.Cut(f.Path, "/"); !slices.Contains(bi.Dirs, d) {
			p = append(p, fmt.Sprintf("kernel/patches/%s：不在 BUILD-INFO.txt 的模块目录（%s）下", f.Path, strings.Join(bi.Dirs, "、")))
		}
	}
	var out []moduleNotices
	for _, d := range bi.Dirs {
		var patches, files []string     // 补丁文件名按打补丁的顺序;被改的文件按第一次出现的顺序
		byFile := map[string][]string{} // 被改的文件 → 改动它的补丁(不带 .patch)
		for _, f := range bi.Patches {
			// 与 kernel/build.sh 相同:只看模块目录里直接放着的 *.patch,按文件名的字节序。
			md, name, _ := strings.Cut(f.Path, "/")
			if md != d || strings.Contains(name, "/") || !strings.HasSuffix(name, ".patch") {
				continue
			}
			data, err := os.ReadFile(filepath.Join(dir, "kernel", "patches", d, name))
			if err != nil || fmt.Sprintf("%x", sha256.Sum256(data)) != f.SHA256 {
				p = append(p, fmt.Sprintf("kernel/patches/%s：缺失，或与 BUILD-INFO.txt 记录的 SHA-256 不同", f.Path))
				continue
			}
			patches = append(patches, name)
			for _, rel := range patchedFiles(data) {
				if byFile[rel] == nil {
					files = append(files, rel)
				}
				byFile[rel] = append(byFile[rel], strings.TrimSuffix(name, ".patch"))
			}
		}
		if len(patches) == 0 {
			continue
		}
		for _, rel := range files {
			want := modificationNotice(bi.Modified, byFile[rel])
			got, err := firstLine(filepath.Join(dir, "src", d, filepath.FromSlash(rel)))
			switch {
			case err != nil:
				p = append(p, fmt.Sprintf("src/%s/%s：读不出（%v）", d, rel, err))
			case got != want:
				p = append(p, fmt.Sprintf("src/%s/%s：第一行应为修改声明「%s」，实为「%s」", d, rel, want, got))
			}
		}
		shown := "src/" + d + "/" + modificationsName
		data, err := os.ReadFile(filepath.Join(dir, "src", d, modificationsName))
		if err != nil {
			p = append(p, shown+"：缺失")
		} else {
			lines := strings.Split(string(data), "\n")
			if !strings.Contains(string(data), "修改日期 "+bi.Modified+"。") {
				p = append(p, fmt.Sprintf("%s 里没有「修改日期 %s。」", shown, bi.Modified))
			}
			for _, n := range patches {
				if !slices.Contains(lines, "### "+n) {
					p = append(p, fmt.Sprintf("%s 里没有补丁 %s", shown, n))
				}
			}
			for _, f := range bi.Overlay {
				if od, rel, _ := strings.Cut(f.Path, "/"); od == d && !slices.Contains(lines, "- `"+rel+"`") {
					p = append(p, fmt.Sprintf("%s 里没有新增文件 %s", shown, rel))
				}
			}
		}
		out = append(out, moduleNotices{Dir: d, Files: len(files)})
	}
	if len(p) > 0 {
		return nil, errors.New(strings.Join(p, "；"))
	}
	if len(out) == 0 {
		return nil, errors.New("BUILD-INFO.txt 里没有补丁，没有修改声明可核对")
	}
	return out, nil
}

// patchedFiles 补丁改动的文件(模块内相对路径,按在补丁里出现的顺序),取法与 kernel/build.sh 的 patch_files 相同:
// 「+++ b/」之后到第一个空白为止。
func patchedFiles(data []byte) []string {
	var out []string
	for _, l := range strings.Split(string(data), "\n") {
		if rest, ok := strings.CutPrefix(l, "+++ b/"); ok {
			if i := strings.IndexFunc(rest, unicode.IsSpace); i >= 0 {
				rest = rest[:i]
			}
			out = append(out, rest)
		}
	}
	return out
}

// firstLine 文件的第一行(不含换行)。
func firstLine(p string) (string, error) {
	f, err := os.Open(p)
	if err != nil {
		return "", err
	}
	defer f.Close()
	line, err := bufio.NewReader(f).ReadString('\n')
	if err != nil && !errors.Is(err, io.EOF) {
		return "", err
	}
	return strings.TrimSuffix(line, "\n"), nil
}

// runKernelModified 核对解开的内核源码包里的修改声明(见 checkModificationNotices)。通过时每个打过补丁的模块打印一行
// 「模块目录\t被补丁改过的文件数」。
func runKernelModified(fs *flag.FlagSet, args []string) error {
	dir := fs.String("dir", "", "解开的内核源码包的顶层目录（含 BUILD-INFO.txt、kernel/patches/ 与 src/）")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if err := required("dir", *dir); err != nil {
		return err
	}
	mods, err := checkModificationNotices(*dir)
	if err != nil {
		return err
	}
	for _, m := range mods {
		fmt.Printf("%s\t%d\n", m.Dir, m.Files)
	}
	return nil
}

// readAllowedLicenses 读 provenance/components.json 的 allowedLicenses:来源核查与内核打包共用的许可允许清单。
func readAllowedLicenses(p string) ([]string, error) {
	data, err := os.ReadFile(p)
	if err != nil {
		return nil, err
	}
	var m struct {
		AllowedLicenses []string `json:"allowedLicenses"`
	}
	if err := json.Unmarshal(data, &m); err != nil {
		return nil, fmt.Errorf("%s:%w", filepath.Base(p), err)
	}
	if len(m.AllowedLicenses) == 0 {
		return nil, fmt.Errorf("%s 里没有 allowedLicenses", filepath.Base(p))
	}
	return m.AllowedLicenses, nil
}

var licenseSplitRE = regexp.MustCompile(`\s+(?:AND|OR)\s+`)

// licenseAllowed SPDX 表达式里以 AND / OR 连接的每一项都在允许清单内(与来源核查 tools/repocheck 的规则相同)。
func licenseAllowed(expr string, allowed []string) bool {
	for _, part := range licenseSplitRE.Split(strings.Trim(expr, "()"), -1) {
		if !slices.Contains(allowed, strings.TrimSpace(strings.Trim(part, "()"))) {
			return false
		}
	}
	return true
}

// licenseEntry licenses.txt 里一个模块的登记:许可表达式(SPDX)与许可文件的 SHA-256。
type licenseEntry struct {
	license string
	files   map[string]string
}

// readLicenseTable 读许可登记表。格式:「#」开头为注释;不缩进的行是「模块路径 许可表达式」;
// 其后缩进的行是该模块根目录里的「许可文件名 SHA-256」,每个许可文件一行。
func readLicenseTable(p string) (map[string]*licenseEntry, error) {
	f, err := os.Open(p)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	table := map[string]*licenseEntry{}
	var cur *licenseEntry
	sc := bufio.NewScanner(f)
	for n := 1; sc.Scan(); n++ {
		line := sc.Text()
		trimmed := strings.TrimSpace(line)
		if trimmed == "" || strings.HasPrefix(trimmed, "#") {
			continue
		}
		fields := strings.Fields(trimmed)
		if line[0] == ' ' || line[0] == '\t' {
			if cur == nil || len(fields) != 2 || !sha256RE.MatchString(fields[1]) {
				return nil, fmt.Errorf("%s:%d:应为「许可文件名 SHA-256」", filepath.Base(p), n)
			}
			cur.files[fields[0]] = fields[1]
			continue
		}
		if len(fields) < 2 {
			return nil, fmt.Errorf("%s:%d:应为「模块路径 许可表达式」", filepath.Base(p), n)
		}
		if table[fields[0]] != nil {
			return nil, fmt.Errorf("%s:%d:模块 %s 重复登记", filepath.Base(p), n, fields[0])
		}
		cur = &licenseEntry{license: strings.Join(fields[1:], " "), files: map[string]string{}}
		table[fields[0]] = cur
	}
	return table, sc.Err()
}

// licenseFiles 模块根目录里名字以 LICENSE / LICENCE / COPYING / NOTICE 开头(不分大小写)的文件,按名字排序。
func licenseFiles(dir string) ([]string, error) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil, err
	}
	var out []string
	for _, e := range entries {
		up := strings.ToUpper(e.Name())
		if e.Type().IsRegular() && (strings.HasPrefix(up, "LICENSE") || strings.HasPrefix(up, "LICENCE") ||
			strings.HasPrefix(up, "COPYING") || strings.HasPrefix(up, "NOTICE")) {
			out = append(out, e.Name())
		}
	}
	return out, nil
}

type linkedModule struct {
	path, version, shown, dir string
}

// runKernelNotices 按内核二进制内嵌的模块清单(含主模块)写许可说明:每个模块的路径、版本、许可与许可全文。
// 许可名取自登记表;模块根目录没有许可文件、未登记、许可文件与登记的 SHA-256 不符,或许可不在允许清单
// (provenance/components.json 的 allowedLicenses)里时失败,并列出全部问题。
func runKernelNotices(fs *flag.FlagSet, args []string) error {
	bin := fs.String("bin", "", "内核二进制")
	mainMod := fs.String("main", "", "主模块 路径@版本")
	mainDir := fs.String("main-dir", "", "主模块根目录")
	mods := fs.String("mods", "", "模块目录清单：每行「路径\\t版本\\t目录」（被替换的模块写替换前的路径与版本、替换后的目录）")
	tablePath := fs.String("table", "", "许可登记表")
	allowedPath := fs.String("allowed", "", "带 allowedLicenses 的来源清单（provenance/components.json）")
	out := fs.String("out", "", "输出的 Markdown")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if err := required("bin", *bin, "main", *mainMod, "main-dir", *mainDir, "mods", *mods, "table", *tablePath,
		"allowed", *allowedPath, "out", *out); err != nil {
		return err
	}
	allowed, err := readAllowedLicenses(*allowedPath)
	if err != nil {
		return err
	}
	bi, err := buildinfo.ReadFile(*bin)
	if err != nil {
		return err
	}
	mainPath, mainVer, ok := strings.Cut(*mainMod, "@")
	if !ok || bi.Main.Path != mainPath {
		return fmt.Errorf("内核的主模块是 %q，不是 %q", bi.Main.Path, *mainMod)
	}
	dirs := map[string]string{}
	data, err := os.ReadFile(*mods)
	if err != nil {
		return err
	}
	for _, line := range strings.Split(strings.TrimSpace(string(data)), "\n") {
		if f := strings.Split(line, "\t"); len(f) == 3 && f[2] != "" {
			dirs[f[0]+"@"+f[1]] = f[2]
		}
	}
	table, err := readLicenseTable(*tablePath)
	if err != nil {
		return err
	}

	list := []linkedModule{{path: mainPath, version: mainVer, shown: mainVer + "，含本仓库的补丁与新增文件", dir: *mainDir}}
	var deps []linkedModule
	for _, d := range bi.Deps {
		// 二进制里的模块清单以替换前的路径与版本记录被替换的模块;模块目录清单里它的目录是替换后的目录。
		m := linkedModule{path: d.Path, version: d.Version, shown: d.Version, dir: dirs[d.Path+"@"+d.Version]}
		if d.Replace != nil {
			m.shown = d.Version + "，含本仓库的补丁"
		}
		deps = append(deps, m)
	}
	sort.Slice(deps, func(i, j int) bool { return deps[i].path < deps[j].path })
	list = append(list, deps...)

	var problems, suggest []string
	linked := map[string]bool{}
	for _, m := range list {
		linked[m.path] = true
	}
	for _, mod := range slices.Sorted(maps.Keys(table)) {
		if !linked[mod] {
			problems = append(problems, fmt.Sprintf("%s：登记表里有，内核没有链接它（删掉这条登记）", mod))
		}
	}
	texts := map[string][][2]string{}
	for _, m := range list {
		if m.dir == "" {
			problems = append(problems, fmt.Sprintf("%s %s：找不到模块目录", m.path, m.version))
			continue
		}
		names, err := licenseFiles(m.dir)
		if err != nil {
			return err
		}
		if len(names) == 0 {
			problems = append(problems, fmt.Sprintf("%s %s：模块根目录没有 LICENSE / COPYING / NOTICE 文件", m.path, m.version))
			continue
		}
		var block strings.Builder
		fmt.Fprintf(&block, "%s <许可>\n", m.path)
		have := map[string]string{}
		for _, n := range names {
			b, err := os.ReadFile(filepath.Join(m.dir, n))
			if err != nil {
				return err
			}
			h, _ := fileSHA256(filepath.Join(m.dir, n))
			have[n] = h
			fmt.Fprintf(&block, "  %s %s\n", n, h)
			texts[m.path] = append(texts[m.path], [2]string{n, string(b)})
		}
		e := table[m.path]
		switch {
		case e == nil:
			problems = append(problems, fmt.Sprintf("%s %s：许可未登记", m.path, m.version))
			suggest = append(suggest, block.String())
		case !sameFiles(e.files, have):
			problems = append(problems, fmt.Sprintf("%s %s：许可文件与登记的不同（文件名或内容变了）", m.path, m.version))
			suggest = append(suggest, block.String())
		case !licenseAllowed(e.license, allowed):
			problems = append(problems, fmt.Sprintf("%s %s：许可 %s 不在允许清单（%s 的 allowedLicenses）里", m.path, m.version, e.license, *allowedPath))
		}
	}
	if len(problems) > 0 {
		msg := "内核许可核对未通过：\n  " + strings.Join(problems, "\n  ")
		if len(suggest) > 0 {
			msg += "\n人工核对许可文本后，在 " + *tablePath + " 里登记（把 <许可> 换成 SPDX 表达式）：\n" + strings.Join(suggest, "")
		}
		return errors.New(msg)
	}

	var b strings.Builder
	b.WriteString("# 内核链接的 Go 模块许可\n\n")
	b.WriteString("Wayfinder 的内核（`bin/kernel`）由上游 sing-box（GPL-3.0-or-later）的源码加本仓库的补丁与新增文件构建，自称 wayfinder-kernel。\n")
	b.WriteString("感谢 sing-box 的作者与贡献者；本项目与 sing-box 上游没有隶属关系，也未获其认可或背书。\n")
	b.WriteString("下表按内核二进制内嵌的模块清单列出它链接的每个 Go 模块，其后是各模块根目录里许可文件的全文。\n")
	b.WriteString("标明「含本仓库的补丁」的模块，打过补丁的源码在内核对应源码包的 `src/` 目录里。\n")
	b.WriteString("由 `packaging/kernel/build.sh` 生成。\n\n")
	b.WriteString("| 模块 | 版本 | 许可 |\n| --- | --- | --- |\n")
	for _, m := range list {
		fmt.Fprintf(&b, "| %s | %s | %s |\n", m.path, m.shown, table[m.path].license)
	}
	for _, m := range list {
		fmt.Fprintf(&b, "\n## %s %s\n\n许可：%s\n", m.path, m.shown, table[m.path].license)
		for _, t := range texts[m.path] {
			text := strings.TrimRight(strings.TrimLeft(t[1], "\r\n"), " \t\r\n")
			fence := "```"
			for strings.Contains(text, fence) {
				fence += "`"
			}
			fmt.Fprintf(&b, "\n### %s\n\n%s\n%s\n%s\n", t[0], fence, text, fence)
		}
	}
	if err := os.WriteFile(*out, []byte(b.String()), 0o644); err != nil {
		return err
	}
	fmt.Printf("内核许可说明：%d 个模块\n", len(list))
	return nil
}

func sameFiles(a, b map[string]string) bool {
	if len(a) != len(b) {
		return false
	}
	for k, v := range a {
		if b[k] != v {
			return false
		}
	}
	return true
}
