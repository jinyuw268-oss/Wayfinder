package main

import (
	"bufio"
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"flag"
	"fmt"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"slices"
	"sort"
	"strconv"
	"strings"
)

// kernelInputs 本仓库里内核构建的输入(kernel/versions.conf、kernel/patches/、kernel/overlay/)读出并核对后的结果。
type kernelInputs struct {
	Version  string // 由 versions.conf 推出的版本串
	Go       string // KERNEL_GO_TOOLCHAIN
	Tags     string // KERNEL_TAGS
	Modified string // KERNEL_MODIFIED:补丁集最近一次改动的年月,即修改声明里的日期
	// Modules 第一项是主模块(Sum 取自面板 go.sum),其后是 PATCH_MODULES 列出的依赖模块(只有 Path:
	// 版本与校验值由上游 go.mod / go.sum 决定,kernel/build.sh 取用时核对)。Dirs 是对应的模块目录名。
	Modules []kernelModule
	Dirs    []string
	Patches []fileSum // 相对 kernel/patches/ 的路径,按字节序
	Overlay []fileSum // 相对 kernel/overlay/ 的路径,按字节序
}

// fileSum 一个文件的相对路径(正斜杠)与 SHA-256。
type fileSum struct {
	Path   string
	SHA256 string
}

var (
	envLineRE   = regexp.MustCompile(`^([A-Z][A-Z0-9_]*)=("[^"$\\` + "`" + `]*"|[^"'$\\\s` + "`" + `]*)$`)
	goVersionRE = regexp.MustCompile(`^go[0-9]+\.[0-9]+(\.[0-9]+)?$`)
	patchNameRE = regexp.MustCompile(`^[0-9]{4}-[a-z0-9]+(-[a-z0-9]+)*\.patch$`)
	hunkRE      = regexp.MustCompile(`^@@ -[0-9]+(?:,([0-9]+))? \+[0-9]+(?:,([0-9]+))? @@`)
	// modifiedRE 修改声明的日期(versions.conf 的 KERNEL_MODIFIED、BUILD-INFO.txt 的 modified):年月 YYYY-MM。
	modifiedRE = regexp.MustCompile(`^[0-9]{4}-(0[1-9]|1[0-2])$`)
)

// readVersionsEnv 读 kernel/versions.conf。它是 bash 语法、只放变量;这里只认「名字=值」与「名字="值"」两种写法,
// 值里不能有 $、反引号、反斜杠与引号(不展开任何东西),其余写法一律报错,免得与 kernel/build.sh 读到的不一样。
func readVersionsEnv(p string) (map[string]string, error) {
	data, err := os.ReadFile(p)
	if err != nil {
		return nil, err
	}
	env := map[string]string{}
	for n, line := range strings.Split(string(data), "\n") {
		line = strings.TrimSpace(line)
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		m := envLineRE.FindStringSubmatch(line)
		if m == nil {
			return nil, fmt.Errorf("%s:%d:只认「名字=值」或「名字=\"值\"」（值里不能有 $、反引号、反斜杠与引号）", filepath.Base(p), n+1)
		}
		if _, dup := env[m[1]]; dup {
			return nil, fmt.Errorf("%s:%d:%s 重复", filepath.Base(p), n+1, m[1])
		}
		env[m[1]] = strings.Trim(m[2], `"`)
	}
	return env, nil
}

// goSumLine 取 go.sum 里模块源码(不是 /go.mod)的 h1 校验值。
func goSumLine(p, mod, version string) (string, error) {
	f, err := os.Open(p)
	if err != nil {
		return "", err
	}
	defer f.Close()
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		if fields := strings.Fields(sc.Text()); len(fields) == 3 && fields[0] == mod && fields[1] == version {
			return fields[2], nil
		}
	}
	if err := sc.Err(); err != nil {
		return "", err
	}
	return "", fmt.Errorf("%s 里没有 %s %s 的校验值", filepath.Base(p), mod, version)
}

// loadKernelInputs 读出并核对仓库里的内核构建输入:versions.conf 的各项、kernel/patches/ 与 kernel/overlay/ 的布局,
// 以及每个补丁的格式(见 checkPatch)。补丁或新增文件为空时报错:那样构建出的是上游原样的内核。
func loadKernelInputs(repo string) (*kernelInputs, error) {
	env, err := readVersionsEnv(filepath.Join(repo, "kernel", "versions.conf"))
	if err != nil {
		return nil, err
	}
	var missing []string
	for _, k := range []string{"UPSTREAM_MODULE", "UPSTREAM_VERSION", "PATCH_MODULES", "KERNEL_GO_TOOLCHAIN", "KERNEL_TAGS", "KERNEL_REVISION", "KERNEL_MODIFIED"} {
		if env[k] == "" {
			missing = append(missing, k)
		}
	}
	if len(missing) > 0 {
		return nil, fmt.Errorf("kernel/versions.conf 缺少 %s", strings.Join(missing, "、"))
	}
	ki := &kernelInputs{
		Version:  strings.TrimPrefix(env["UPSTREAM_VERSION"], "v") + "-wayfinder." + env["KERNEL_REVISION"],
		Go:       env["KERNEL_GO_TOOLCHAIN"],
		Tags:     env["KERNEL_TAGS"],
		Modified: env["KERNEL_MODIFIED"],
	}
	if !kernelVersionRE.MatchString(ki.Version) {
		return nil, fmt.Errorf("由 kernel/versions.conf 得到的版本串 %q 不是 Wayfinder 内核的版本串（KERNEL_REVISION 至少为 1）", ki.Version)
	}
	if !goVersionRE.MatchString(ki.Go) {
		return nil, fmt.Errorf("kernel/versions.conf 的 KERNEL_GO_TOOLCHAIN %q 不合法", ki.Go)
	}
	if !modifiedRE.MatchString(ki.Modified) {
		return nil, fmt.Errorf("kernel/versions.conf 的 KERNEL_MODIFIED %q 不是年月（YYYY-MM）", ki.Modified)
	}
	mainMod := env["UPSTREAM_MODULE"]
	sum, err := goSumLine(filepath.Join(repo, "go.sum"), mainMod, env["UPSTREAM_VERSION"])
	if err != nil {
		return nil, err
	}
	ki.Modules = []kernelModule{{Path: mainMod, Version: env["UPSTREAM_VERSION"], Sum: sum}}
	ki.Dirs = []string{path.Base(mainMod)}
	for _, e := range strings.Fields(env["PATCH_MODULES"]) {
		name, p, ok := strings.Cut(e, "=")
		if !ok || name == "" || p == "" || strings.ContainsAny(name, "/\\") || name == "." || name == ".." {
			return nil, fmt.Errorf("kernel/versions.conf 的 PATCH_MODULES 项 %q 应为「目录名=模块路径」", e)
		}
		if slices.Contains(ki.Dirs, name) {
			return nil, fmt.Errorf("kernel/versions.conf 的 PATCH_MODULES 里模块目录 %s 重复", name)
		}
		ki.Modules = append(ki.Modules, kernelModule{Path: p})
		ki.Dirs = append(ki.Dirs, name)
	}
	var problems []string
	ki.Patches, problems = kernelFileList(filepath.Join(repo, "kernel", "patches"), "kernel/patches", ki.Dirs, true)
	var more []string
	ki.Overlay, more = kernelFileList(filepath.Join(repo, "kernel", "overlay"), "kernel/overlay", ki.Dirs, false)
	problems = append(problems, more...)
	if len(problems) == 0 && (len(ki.Patches) == 0 || len(ki.Overlay) == 0) {
		problems = append(problems, "kernel/patches/ 或 kernel/overlay/ 是空的：构建出的会是上游原样的内核")
	}
	if len(problems) > 0 {
		return nil, errors.New(strings.Join(problems, "；"))
	}
	return ki, nil
}

// kernelFileList 列出 root 下的文件及其 SHA-256(相对路径,按字节序)。每个文件都要在某个模块目录下
// (kernel/build.sh 只处理 versions.conf 列出的模块目录,别处的文件会被悄悄忽略);patches 为真时还要求文件就在
// 模块目录里、名为 <四位序号>-<说明>.patch,并核对补丁格式。目录不存在时为空清单。
func kernelFileList(root, shown string, dirs []string, patches bool) ([]fileSum, []string) {
	files, err := listFiles(root)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, []string{fmt.Sprintf("%s:%v", shown, err)}
	}
	var out []fileSum
	var problems []string
	for _, f := range files {
		name := shown + "/" + f.Path
		dir, rest, _ := strings.Cut(f.Path, "/")
		if !slices.Contains(dirs, dir) || rest == "" {
			problems = append(problems, fmt.Sprintf("%s：不在 kernel/versions.conf 列出的模块目录（%s）下，kernel/build.sh 不会用到它", name, strings.Join(dirs, "、")))
			continue
		}
		if patches {
			if strings.Contains(rest, "/") || !patchNameRE.MatchString(rest) {
				problems = append(problems, fmt.Sprintf("%s：补丁应放在模块目录里，名为 <四位序号>-<说明>.patch（小写字母、数字与 -）", name))
				continue
			}
			data, err := os.ReadFile(filepath.Join(root, filepath.FromSlash(f.Path)))
			if err != nil {
				problems = append(problems, fmt.Sprintf("%s:%v", name, err))
				continue
			}
			if err := checkPatch(data); err != nil {
				problems = append(problems, fmt.Sprintf("%s:%v", name, err))
				continue
			}
		}
		sum, err := fileSHA256(filepath.Join(root, filepath.FromSlash(f.Path)))
		if err != nil {
			problems = append(problems, fmt.Sprintf("%s:%v", name, err))
			continue
		}
		out = append(out, fileSum{Path: f.Path, SHA256: sum})
	}
	return out, problems
}

// checkPatch 核对补丁是对上游已有文件的统一 diff(patch -p1 打在模块根目录上):每个文件以「--- a/<路径>」
// 「+++ b/<同一路径>」开头,其后至少一个改动块,改动块里的行数与块头相符;不能有二进制块,也不能新建、删除或改名文件
// (新增文件放 kernel/overlay/)。上下文是否与上游一致由 kernel/build.sh 打补丁时核对(不允许偏差)。
func checkPatch(data []byte) error {
	if bytes.IndexByte(data, 0) >= 0 {
		return errors.New("含 NUL 字节，不是文本补丁")
	}
	lines := strings.Split(string(data), "\n")
	files := 0
	for i := 0; i < len(lines); i++ {
		l := lines[i]
		switch {
		case strings.HasPrefix(l, "GIT binary patch") || strings.HasPrefix(l, "Binary files "):
			return fmt.Errorf("第 %d 行：不能有二进制块", i+1)
		case strings.HasPrefix(l, "--- "):
			if i+1 >= len(lines) || !strings.HasPrefix(lines[i+1], "+++ ") {
				return fmt.Errorf("第 %d 行：「---」的下一行应是「+++」", i+1)
			}
			a, b := diffPath(l[4:]), diffPath(lines[i+1][4:])
			if !strings.HasPrefix(a, "a/") || !strings.HasPrefix(b, "b/") || len(a) < 3 || a[2:] != b[2:] {
				return fmt.Errorf("第 %d 行：应为「--- a/<路径>」与「+++ b/<同一路径>」（修改上游已有文件），实为 %q 与 %q", i+1, a, b)
			}
			i++
			hunks := 0
			for i+1 < len(lines) && strings.HasPrefix(lines[i+1], "@@ ") {
				i++
				m := hunkRE.FindStringSubmatch(lines[i])
				if m == nil {
					return fmt.Errorf("第 %d 行：改动块头不合法", i+1)
				}
				oldN, newN := hunkCount(m[1]), hunkCount(m[2])
				for oldN > 0 || newN > 0 {
					i++
					if i >= len(lines) {
						return errors.New("最后一个改动块不完整")
					}
					switch t := lines[i]; {
					case t == "" || strings.HasPrefix(t, " "):
						oldN--
						newN--
					case strings.HasPrefix(t, "-"):
						oldN--
					case strings.HasPrefix(t, "+"):
						newN--
					case strings.HasPrefix(t, `\`):
					default:
						return fmt.Errorf("第 %d 行：改动块里的行应以空格、- 或 + 开头", i+1)
					}
					if oldN < 0 || newN < 0 {
						return fmt.Errorf("第 %d 行：改动块的行数与块头不符", i+1)
					}
				}
				for i+1 < len(lines) && strings.HasPrefix(lines[i+1], `\`) {
					i++
				}
				hunks++
			}
			if hunks == 0 {
				return fmt.Errorf("%s 没有改动块", a[2:])
			}
			files++
		}
	}
	if files == 0 {
		return errors.New("没有改动块")
	}
	return nil
}

// diffPath 取 diff 文件头里的路径(去掉 GNU diff 写在制表符后面的时间)。
func diffPath(s string) string {
	s, _, _ = strings.Cut(s, "\t")
	return strings.TrimRight(s, " \r")
}

// hunkCount 改动块头里省略的行数为 1。
func hunkCount(s string) int {
	if s == "" {
		return 1
	}
	n, err := strconv.Atoi(s)
	if err != nil {
		return -1
	}
	return n
}

// digestFiles 一组文件的摘要(见 kernelFiles)。list 须按路径的字节序排列。
func digestFiles(list []fileSum) kernelFiles {
	h := sha256.New()
	for _, f := range list {
		fmt.Fprintf(h, "%s  %s\n", f.SHA256, f.Path)
	}
	return kernelFiles{Files: len(list), SHA256: hex.EncodeToString(h.Sum(nil))}
}

// kernelBuildInfo kernel/build.sh 写的 BUILD-INFO.txt。Modified 是修改声明的日期(versions.conf 的 KERNEL_MODIFIED):
// kernel/build.sh 把它写进每个被补丁改过的上游文件开头的声明与各模块根目录的 WAYFINDER-MODIFICATIONS.md。
type kernelBuildInfo struct {
	Version, Modified, Go, Target, Tags, LDFlags, BinarySHA256 string
	Modules                                                    []kernelModule
	Dirs                                                       []string
	Patches, Overlay                                           []fileSum // 相对 kernel/patches/、kernel/overlay/ 的路径,按字节序
}

// readKernelBuildInfo 读 BUILD-INFO.txt(每行「项=值」)。不认识的项也报错:kernel/build.sh 记下了新的构建输入时,
// 打包这边要跟着核对,不能悄悄放过。modified 只有打过补丁的构建才写,打包只发这种构建,所以它也是必填项。
func readKernelBuildInfo(p string) (*kernelBuildInfo, error) {
	data, err := os.ReadFile(p)
	if err != nil {
		return nil, err
	}
	bi := &kernelBuildInfo{}
	single := map[string]*string{"version": &bi.Version, "modified": &bi.Modified, "go": &bi.Go, "target": &bi.Target,
		"tags": &bi.Tags, "ldflags": &bi.LDFlags, "binary-sha256": &bi.BinarySHA256}
	seen := map[string]bool{}
	for n, line := range strings.Split(strings.TrimRight(string(data), "\n"), "\n") {
		key, val, ok := strings.Cut(line, "=")
		bad := func(what string) error { return fmt.Errorf("%s:%d:%s", filepath.Base(p), n+1, what) }
		if !ok {
			return nil, bad("应为「项=值」")
		}
		switch key {
		case "module":
			f := strings.Fields(val)
			if len(f) != 4 || !strings.HasPrefix(f[2], "v") || !strings.HasPrefix(f[3], "h1:") {
				return nil, bad("module 应为「目录名 模块路径 版本 h1 校验值」")
			}
			bi.Dirs = append(bi.Dirs, f[0])
			bi.Modules = append(bi.Modules, kernelModule{Path: f[1], Version: f[2], Sum: f[3]})
		case "patches", "overlay":
			sum, file, ok := strings.Cut(val, " ")
			rel, under := strings.CutPrefix(file, "kernel/"+key+"/")
			if !ok || !sha256RE.MatchString(sum) || !under || rel == "" {
				return nil, bad(key + " 应为「SHA-256 kernel/" + key + "/<路径>」")
			}
			if key == "patches" {
				bi.Patches = append(bi.Patches, fileSum{Path: rel, SHA256: sum})
			} else {
				bi.Overlay = append(bi.Overlay, fileSum{Path: rel, SHA256: sum})
			}
		default:
			dst := single[key]
			if dst == nil {
				return nil, bad("不认识的项 " + key)
			}
			if seen[key] {
				return nil, bad(key + " 重复")
			}
			seen[key] = true
			*dst = val
		}
	}
	for k := range single {
		if !seen[k] {
			return nil, fmt.Errorf("%s：缺少 %s", filepath.Base(p), k)
		}
	}
	if !sha256RE.MatchString(bi.BinarySHA256) {
		return nil, fmt.Errorf("%s:binary-sha256 不是 SHA-256", filepath.Base(p))
	}
	if !modifiedRE.MatchString(bi.Modified) {
		return nil, fmt.Errorf("%s:modified %q 不是年月（YYYY-MM）", filepath.Base(p), bi.Modified)
	}
	for _, l := range [][]fileSum{bi.Patches, bi.Overlay} {
		sort.Slice(l, func(i, j int) bool { return l[i].Path < l[j].Path })
	}
	return bi, nil
}

// runKernelInputs 核对仓库里的内核构建输入(见 loadKernelInputs),通过时打印三行:内核的 Go 工具链、
// 由 versions.conf 推出的版本串、一行摘要。
func runKernelInputs(fs *flag.FlagSet, args []string) error {
	repo := fs.String("repo", "", "仓库根目录")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if err := required("repo", *repo); err != nil {
		return err
	}
	ki, err := loadKernelInputs(*repo)
	if err != nil {
		return err
	}
	fmt.Println(ki.Go)
	fmt.Println(ki.Version)
	fmt.Printf("补丁 %d 个、新增文件 %d 个，模块目录 %s\n", len(ki.Patches), len(ki.Overlay), strings.Join(ki.Dirs, " "))
	return nil
}
