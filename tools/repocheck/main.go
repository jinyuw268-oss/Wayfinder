// Command repocheck 是可发布目录的来源核查门禁(需求 1.6、20.4、21)。默认检查工作区里受 git 跟踪
// 以及新建未忽略的全部文件:
//
//  1. 来源登记:每个文件都按 provenance/*.json 的规则归到一个来源组件,组件类别只能是
//     upstream(开源地基照用)/ third-party(第三方素材)/ original(原创);规则指向「原版自加需重写」条目的文件
//     一律判失败;来源清单片段(provenance/lanes/<代号>.json)只能登记 laneDirs 给该代号登记的目录下的文件;
//  2. 二进制与大文件:含 NUL 字节或超过 2 MiB 的文件必须归在允许二进制的组件里;
//  3. 来源措辞与旧名:路径与文本里不得出现描述代码来历的措辞(词表在 wording.go,以 Unicode 转义写出),
//     也不得出现旧项目的名字(wording.go 里只存摘要);提交信息同样检查;
//  4. 依赖登记:go.mod 的直接依赖、web/package.json 的依赖都要登记许可,且许可在允许清单内;
//  5. 冻结契约:contracts.lock 记录的冻结文件哈希必须与现状一致;
//  6. 私有禁用清单(可选):环境变量 WAYFINDER_PRIVATE_DENYLIST 指向仓库外的清单时,逐个比对文件哈希与文件名。
//
// 用法(仓库内任意目录):
//
//	go run ./tools/repocheck                   全部检查(开发期,「原版自加」条目允许处于未完成状态)
//	go run ./tools/repocheck -release          发布门禁:另要求全部「原版自加」条目已重写或标明本版不做,并检查提交信息
//	go run ./tools/repocheck -index            只检查暂存区(pre-commit 钩子用,内容取自暂存区)
//	go run ./tools/repocheck -commit-msg FILE  检查一条提交信息(commit-msg 钩子用)
//	go run ./tools/repocheck -update-lock      重算 contracts.lock(改动契约文件后使用)
//	go run ./tools/repocheck -install-hooks    把 .githooks/ 下的钩子装进本仓库(所有 worktree 共用)
//	go run ./tools/repocheck -go-notices FILE  汇总面板二进制链接的 Go 模块许可文本(打包附带)
package main

import (
	"bufio"
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"regexp"
	"slices"
	"sort"
	"strings"
)

const maxPlainSize = 2 << 20

type report struct {
	failures []string
	notes    []string
}

func (r *report) fail(format string, args ...any) {
	r.failures = append(r.failures, fmt.Sprintf(format, args...))
}
func (r *report) note(format string, args ...any) {
	r.notes = append(r.notes, fmt.Sprintf(format, args...))
}

func main() {
	var (
		release      = flag.Bool("release", false, "发布门禁")
		index        = flag.Bool("index", false, "只检查暂存区")
		commitMsg    = flag.String("commit-msg", "", "检查一条提交信息")
		updateLock   = flag.Bool("update-lock", false, "重算 contracts.lock")
		installHooks = flag.Bool("install-hooks", false, "安装 git 钩子")
		goNotices    = flag.String("go-notices", "", "写出 Go 依赖许可汇总")
	)
	flag.Parse()
	root, err := gitOutput("", "rev-parse", "--show-toplevel")
	if err != nil {
		exitf("不在 git 仓库里：%v", err)
	}
	root = strings.TrimSpace(root)

	switch {
	case *commitMsg != "":
		os.Exit(checkCommitMessageFile(*commitMsg))
	case *installHooks:
		if err := installGitHooks(root); err != nil {
			exitf("%v", err)
		}
		return
	case *goNotices != "":
		if err := writeGoNotices(root, *goNotices); err != nil {
			exitf("%v", err)
		}
		return
	}

	m, err := loadManifest(root)
	if err != nil {
		exitf("来源清单无法读取：%v", err)
	}
	if *updateLock {
		if err := writeLock(root, m); err != nil {
			exitf("%v", err)
		}
		fmt.Println("repocheck: contracts.lock 已更新")
		return
	}

	files, err := listFiles(root, *index)
	if err != nil {
		exitf("列文件失败：%v", err)
	}
	r := &report{}
	checkFiles(r, m, files)
	checkDependencies(r, root, m)
	checkLock(r, root, m, files)
	checkDenylist(r, files)
	checkReference(r, m, *release)
	if *release {
		checkCommitHistory(r, root)
	}

	for _, n := range r.notes {
		fmt.Println("  ·", n)
	}
	if len(r.failures) > 0 {
		for _, f := range r.failures {
			fmt.Println("  ✗", f)
		}
		fmt.Printf("来源核查未通过：%d 项问题（共检查 %d 个文件）。\n", len(r.failures), len(files))
		os.Exit(1)
	}
	fmt.Printf("来源核查通过：%d 个文件均已登记来源与许可，未发现来源措辞，冻结契约未改动。\n", len(files))
}

func exitf(format string, args ...any) {
	fmt.Fprintf(os.Stderr, "repocheck: "+format+"\n", args...)
	os.Exit(2)
}

// ---- 文件清单 ---------------------------------------------------------------

type file struct {
	path string // 仓库相对、正斜杠
	data []byte
}

func gitOutput(dir string, args ...string) (string, error) {
	cmd := exec.Command("git", append([]string{"-c", "core.quotepath=off"}, args...)...)
	cmd.Dir = dir
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	out, err := cmd.Output()
	if err != nil {
		return "", fmt.Errorf("git %s: %v %s", strings.Join(args, " "), err, strings.TrimSpace(stderr.String()))
	}
	return string(out), nil
}

func listFiles(root string, indexOnly bool) ([]file, error) {
	args := []string{"ls-files", "-z", "--cached", "--others", "--exclude-standard"}
	if indexOnly {
		args = []string{"ls-files", "-z", "--cached"}
	}
	out, err := gitOutput(root, args...)
	if err != nil {
		return nil, err
	}
	var names []string
	for _, n := range strings.Split(out, "\x00") {
		if n != "" && !slices.Contains(names, n) {
			names = append(names, n)
		}
	}
	sort.Strings(names)
	files := make([]file, 0, len(names))
	for _, n := range names {
		var data []byte
		if indexOnly {
			data, err = indexBlob(root, n)
		} else {
			data, err = os.ReadFile(filepath.Join(root, filepath.FromSlash(n)))
		}
		if errors.Is(err, os.ErrNotExist) {
			continue // 已删除但未暂存
		}
		if err != nil {
			return nil, err
		}
		files = append(files, file{path: n, data: data})
	}
	return files, nil
}

func indexBlob(root, name string) ([]byte, error) {
	cmd := exec.Command("git", "cat-file", "blob", ":"+name)
	cmd.Dir = root
	out, err := cmd.Output()
	if err != nil {
		return nil, os.ErrNotExist
	}
	return out, nil
}

func isBinary(data []byte) bool {
	return bytes.IndexByte(data, 0) >= 0
}

// ---- 来源清单 ---------------------------------------------------------------

type component struct {
	Name     string `json:"name"`
	Category string `json:"category"`
	License  string `json:"license"`
	Source   string `json:"source"`
	// Attribution 发布时的标注方式。
	Attribution string `json:"attribution,omitempty"`
	Binary      bool   `json:"binary,omitempty"`
	// Verbatim 原样收录的第三方文本(如许可证全文),不做措辞检查。
	Verbatim bool `json:"verbatim,omitempty"`
}

type rule struct {
	Glob      string `json:"glob"`
	Component string `json:"component"`
	re        *regexp.Regexp
	lane      string
}

type dep struct {
	License  string `json:"license"`
	Category string `json:"category"`
	Use      string `json:"use"`
	// Shipped 是否随产物分发(编进二进制或打进前端产物)。
	Shipped bool `json:"shipped"`
}

type reference struct {
	ID            string   `json:"id"`
	Feature       string   `json:"feature"`
	ImplementedBy []string `json:"implementedBy"`
	Lanes         string   `json:"lanes"`
	// Status pending / in-progress / rewritten / out-of-scope
	Status string `json:"status"`
	Note   string `json:"note,omitempty"`
}

type manifest struct {
	Schema       int                  `json:"schema"`
	Categories   map[string]string    `json:"categories"`
	Licenses     []string             `json:"allowedLicenses"`
	LaneDirs     map[string][]string  `json:"laneDirs"`
	Components   map[string]component `json:"components"`
	Rules        []rule               `json:"rules"`
	Frozen       []string             `json:"frozen"`
	GoModules    map[string]dep       `json:"goModules"`
	NpmPackages  map[string]dep       `json:"npmPackages"`
	NpmDevPolicy string               `json:"npmDevPolicy"`
	Reference    []reference          `json:"reference"`
}

var fileCategories = []string{"upstream", "third-party", "original"}

func loadManifest(root string) (*manifest, error) {
	m := &manifest{}
	if err := readJSON(filepath.Join(root, "provenance", "components.json"), m); err != nil {
		return nil, err
	}
	for i := range m.Rules {
		m.Rules[i].lane = "F"
	}
	lanes, _ := filepath.Glob(filepath.Join(root, "provenance", "lanes", "*.json"))
	sort.Strings(lanes)
	var laneRules []rule
	for _, p := range lanes {
		lane := strings.TrimSuffix(filepath.Base(p), ".json")
		var frag manifest
		if err := readJSON(p, &frag); err != nil {
			return nil, err
		}
		for id, c := range frag.Components {
			if _, dup := m.Components[id]; dup {
				return nil, fmt.Errorf("%s: 组件 %s 与已有组件重名", filepath.Base(p), id)
			}
			m.Components[id] = c
		}
		for _, r := range frag.Rules {
			r.lane = lane
			laneRules = append(laneRules, r)
		}
		for k, v := range frag.GoModules {
			m.GoModules[k] = v
		}
		for k, v := range frag.NpmPackages {
			m.NpmPackages[k] = v
		}
		m.Reference = append(m.Reference, frag.Reference...)
	}
	// 片段的规则先于根规则匹配(更具体),但只能落在 laneDirs 给该片段登记的目录里。
	m.Rules = append(laneRules, m.Rules...)
	for i := range m.Rules {
		re, err := globRegexp(m.Rules[i].Glob)
		if err != nil {
			return nil, err
		}
		m.Rules[i].re = re
	}
	return m, nil
}

func readJSON(p string, v any) error {
	data, err := os.ReadFile(p)
	if err != nil {
		return err
	}
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.DisallowUnknownFields()
	if err := dec.Decode(v); err != nil {
		return fmt.Errorf("%s: %w", filepath.Base(p), err)
	}
	return nil
}

// globRegexp 支持 **(跨目录)、*(目录内)、?(单字符)。
func globRegexp(glob string) (*regexp.Regexp, error) {
	var b strings.Builder
	b.WriteString("^")
	for i := 0; i < len(glob); i++ {
		c := glob[i]
		switch {
		case c == '*' && i+1 < len(glob) && glob[i+1] == '*':
			i++
			if i+1 < len(glob) && glob[i+1] == '/' {
				i++
				b.WriteString("(?:.*/)?")
			} else {
				b.WriteString(".*")
			}
		case c == '*':
			b.WriteString("[^/]*")
		case c == '?':
			b.WriteString("[^/]")
		default:
			b.WriteString(regexp.QuoteMeta(string(c)))
		}
	}
	b.WriteString("$")
	return regexp.Compile(b.String())
}

func (m *manifest) match(p string) (rule, bool) {
	for _, r := range m.Rules {
		if r.re.MatchString(p) {
			return r, true
		}
	}
	return rule{}, false
}

func checkFiles(r *report, m *manifest, files []file) {
	for id, c := range m.Components {
		if !slices.Contains(fileCategories, c.Category) {
			r.fail("组件 %s 的类别 %q 不是 upstream / third-party / original", id, c.Category)
		}
		if c.License == "" {
			r.fail("组件 %s 没有登记许可", id)
		}
	}
	refIDs := map[string]bool{}
	for _, ref := range m.Reference {
		refIDs[ref.ID] = true
	}
	for _, rl := range m.Rules {
		if rl.lane == "F" {
			continue
		}
		owned := false
		for _, dir := range m.LaneDirs[strings.ToLower(rl.lane)] {
			if strings.HasPrefix(rl.Glob, dir) {
				owned = true
			}
		}
		if !owned {
			r.fail("来源清单片段 %s 的规则 %q 不在 laneDirs 给它登记的目录内", strings.ToUpper(rl.lane), rl.Glob)
		}
	}
	counts := map[string]int{}
	for _, f := range files {
		if hit := findWording(f.path); hit != "" {
			r.fail("%s：路径含来源措辞「%s」", f.path, hit)
		}
		if hit := findRetiredName(f.path); hit != "" {
			r.fail("%s：路径含旧名「%s」", f.path, hit)
		}
		rl, ok := m.match(f.path)
		if !ok {
			r.fail("%s：未登记来源（在 provenance/ 里补规则）", f.path)
			continue
		}
		if refIDs[rl.Component] {
			r.fail("%s：登记为原版自加的部分，只能由本仓库自写实现承接，不能以文件形式收录", f.path)
			continue
		}
		c, ok := m.Components[rl.Component]
		if !ok {
			r.fail("%s：规则指向不存在的组件 %s", f.path, rl.Component)
			continue
		}
		counts[rl.Component]++
		bin := isBinary(f.data)
		if (bin || len(f.data) > maxPlainSize) && !c.Binary {
			r.fail("%s：二进制或超过 2 MiB，组件 %s 不允许收录此类文件", f.path, rl.Component)
		}
		if bin || c.Verbatim {
			continue
		}
		for i, line := range strings.Split(string(f.data), "\n") {
			if hit := findWording(line); hit != "" {
				r.fail("%s:%d:来源措辞「%s」", f.path, i+1, hit)
			}
			if hit := findRetiredName(line); hit != "" {
				r.fail("%s:%d:旧名「%s」", f.path, i+1, hit)
			}
		}
	}
	ids := make([]string, 0, len(counts))
	for id := range counts {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	var parts []string
	for _, id := range ids {
		parts = append(parts, fmt.Sprintf("%s=%d", id, counts[id]))
	}
	r.note("来源组件文件数：%s", strings.Join(parts, " "))
}

func checkReference(r *report, m *manifest, release bool) {
	pending := 0
	for _, ref := range m.Reference {
		switch ref.Status {
		case "rewritten", "out-of-scope":
		case "pending", "in-progress":
			pending++
			if release {
				r.fail("原版自加条目 %s（%s）尚未重写，不能发布", ref.ID, ref.Feature)
			}
		default:
			r.fail("原版自加条目 %s 的状态 %q 不合法", ref.ID, ref.Status)
		}
	}
	r.note("原版自加条目 %d 项，其中待重写 %d 项（发布前须为 0）", len(m.Reference), pending)
}

// ---- 依赖 -------------------------------------------------------------------

var goRequireRE = regexp.MustCompile(`^\s*([^\s()]+)\s+v[^\s]+(\s*//\s*indirect)?\s*$`)

func checkDependencies(r *report, root string, m *manifest) {
	allowed := func(lic string) bool {
		for _, part := range regexp.MustCompile(`\s+(?:AND|OR)\s+`).Split(strings.Trim(lic, "()"), -1) {
			if !slices.Contains(m.Licenses, strings.TrimSpace(strings.Trim(part, "()"))) {
				return false
			}
		}
		return true
	}
	gomod, err := os.ReadFile(filepath.Join(root, "go.mod"))
	if err != nil {
		r.fail("读不到 go.mod:%v", err)
		return
	}
	inBlock := false
	for _, line := range strings.Split(string(gomod), "\n") {
		line = strings.TrimSpace(line)
		switch {
		case strings.HasPrefix(line, "require ("):
			inBlock = true
			continue
		case inBlock && line == ")":
			inBlock = false
			continue
		case strings.HasPrefix(line, "require "):
			line = strings.TrimPrefix(line, "require ")
		case !inBlock:
			continue
		}
		mm := goRequireRE.FindStringSubmatch(line)
		if mm == nil {
			continue
		}
		d, ok := m.GoModules[mm[1]]
		if !ok {
			if mm[2] == "" {
				r.fail("go.mod 直接依赖 %s 未在来源清单登记许可", mm[1])
			}
			continue
		}
		if !allowed(d.License) {
			r.fail("Go 依赖 %s 的许可 %q 不在允许清单内", mm[1], d.License)
		}
	}

	var pkg struct {
		Dependencies    map[string]string `json:"dependencies"`
		DevDependencies map[string]string `json:"devDependencies"`
	}
	if data, err := os.ReadFile(filepath.Join(root, "web", "package.json")); err == nil {
		if err := json.Unmarshal(data, &pkg); err != nil {
			r.fail("web/package.json:%v", err)
		}
	}
	for name := range pkg.Dependencies {
		d, ok := m.NpmPackages[name]
		switch {
		case !ok:
			r.fail("前端依赖 %s 未在来源清单登记许可", name)
		case !d.Shipped:
			r.fail("前端运行时依赖 %s 应标为随产物分发（shipped）", name)
		case !allowed(d.License):
			r.fail("前端依赖 %s 的许可 %q 不在允许清单内", name, d.License)
		}
	}
	for name := range pkg.DevDependencies {
		d, ok := m.NpmPackages[name]
		if !ok {
			r.fail("前端开发依赖 %s 未在来源清单登记许可", name)
		} else if !allowed(d.License) {
			r.fail("前端开发依赖 %s 的许可 %q 不在允许清单内", name, d.License)
		}
	}
	// 锁文件里全部包(含传递依赖)的许可都要在允许清单内。
	var lock struct {
		Packages map[string]struct {
			License string `json:"license"`
			Dev     bool   `json:"dev"`
		} `json:"packages"`
	}
	if data, err := os.ReadFile(filepath.Join(root, "web", "package-lock.json")); err == nil {
		if err := json.Unmarshal(data, &lock); err != nil {
			r.fail("web/package-lock.json:%v", err)
		}
		n := 0
		for p, v := range lock.Packages {
			if p == "" {
				continue
			}
			n++
			if v.License == "" || !allowed(v.License) {
				r.fail("前端锁文件里的 %s 许可 %q 不在允许清单内", strings.TrimPrefix(p, "node_modules/"), v.License)
			}
		}
		r.note("前端锁文件 %d 个包的许可均已核对", n)
	}
}

// ---- 冻结契约 ---------------------------------------------------------------

const lockName = "contracts.lock"

func frozenFiles(m *manifest, files []file) ([]file, error) {
	var out []file
	for _, g := range m.Frozen {
		re, err := globRegexp(g)
		if err != nil {
			return nil, err
		}
		found := false
		for _, f := range files {
			if re.MatchString(f.path) {
				out = append(out, f)
				found = true
			}
		}
		if !found {
			return nil, fmt.Errorf("冻结清单项 %q 没有对应文件", g)
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].path < out[j].path })
	return slices.CompactFunc(out, func(a, b file) bool { return a.path == b.path }), nil
}

func hashOf(data []byte) string {
	s := sha256.Sum256(data)
	return hex.EncodeToString(s[:])
}

func writeLock(root string, m *manifest) error {
	files, err := listFiles(root, false)
	if err != nil {
		return err
	}
	frozen, err := frozenFiles(m, files)
	if err != nil {
		return err
	}
	var b strings.Builder
	b.WriteString("# 冻结契约清单：契约文件内容的 SHA-256。\n")
	b.WriteString("# 改动这些文件后执行 go run ./tools/repocheck -update-lock，并在提交说明里写明契约为什么变。\n")
	for _, f := range frozen {
		fmt.Fprintf(&b, "%s  %s\n", hashOf(f.data), f.path)
	}
	return os.WriteFile(filepath.Join(root, lockName), []byte(b.String()), 0o644)
}

func checkLock(r *report, root string, m *manifest, files []file) {
	data, err := os.ReadFile(filepath.Join(root, lockName))
	if err != nil {
		r.fail("读不到 %s:%v", lockName, err)
		return
	}
	want := map[string]string{}
	sc := bufio.NewScanner(bytes.NewReader(data))
	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		h, p, ok := strings.Cut(line, "  ")
		if !ok {
			r.fail("%s 格式不对：%q", lockName, line)
			continue
		}
		want[p] = h
	}
	frozen, err := frozenFiles(m, files)
	if err != nil {
		r.fail("%v", err)
		return
	}
	have := map[string]string{}
	for _, f := range frozen {
		have[f.path] = hashOf(f.data)
	}
	for p, h := range want {
		switch got, ok := have[p]; {
		case !ok:
			r.fail("冻结文件 %s 被删除或改名", p)
		case got != h:
			r.fail("冻结文件 %s 被改动（契约确需变更时执行 go run ./tools/repocheck -update-lock，并在提交说明里写明原因）", p)
		}
	}
	for p := range have {
		if _, ok := want[p]; !ok {
			r.fail("冻结范围内新增了文件 %s（确属契约文件时执行 go run ./tools/repocheck -update-lock）", p)
		}
	}
	r.note("冻结契约 %d 个文件，哈希核对完毕", len(want))
}

// ---- 私有禁用清单 -----------------------------------------------------------

func checkDenylist(r *report, files []file) {
	p := os.Getenv("WAYFINDER_PRIVATE_DENYLIST")
	if p == "" {
		r.note("未设置 WAYFINDER_PRIVATE_DENYLIST，跳过私有禁用清单比对")
		return
	}
	data, err := os.ReadFile(p)
	if err != nil {
		r.fail("私有禁用清单读不到：%v", err)
		return
	}
	hashes := map[string]int{}
	names := map[string]int{}
	for i, line := range strings.Split(string(data), "\n") {
		line = strings.TrimSpace(line)
		switch {
		case strings.HasPrefix(line, "sha256:"):
			hashes[strings.ToLower(strings.TrimPrefix(line, "sha256:"))] = i + 1
		case strings.HasPrefix(line, "name:"):
			names[strings.ToLower(strings.TrimPrefix(line, "name:"))] = i + 1
		}
	}
	for _, f := range files {
		if n, ok := hashes[hashOf(f.data)]; ok {
			r.fail("%s：内容与私有禁用清单第 %d 行登记的文件相同", f.path, n)
		}
		if n, ok := names[strings.ToLower(path.Base(f.path))]; ok {
			r.fail("%s：文件名命中私有禁用清单第 %d 行", f.path, n)
		}
	}
	r.note("私有禁用清单：%d 个哈希、%d 个文件名，比对完毕", len(hashes), len(names))
}

// ---- 提交信息 ---------------------------------------------------------------

var conventionalRE = regexp.MustCompile(`^(feat|fix|docs|style|refactor|perf|test|build|ci|chore|revert)(\([a-z0-9][a-z0-9/_.-]*\))?!?: \S`)

func commitMessageProblems(msg string) []string {
	var lines []string
	for _, l := range strings.Split(strings.ReplaceAll(msg, "\r\n", "\n"), "\n") {
		if !strings.HasPrefix(l, "#") {
			lines = append(lines, l)
		}
	}
	text := strings.TrimSpace(strings.Join(lines, "\n"))
	var problems []string
	subject, _, _ := strings.Cut(text, "\n")
	if !conventionalRE.MatchString(subject) && !strings.HasPrefix(subject, "Merge ") && !strings.HasPrefix(subject, "Revert \"") {
		problems = append(problems, fmt.Sprintf("标题不符合 Conventional Commits:%q", subject))
	}
	if hit := findWording(text); hit != "" {
		problems = append(problems, fmt.Sprintf("含来源措辞「%s」", hit))
	}
	if hit := findRetiredName(text); hit != "" {
		problems = append(problems, fmt.Sprintf("含旧名「%s」", hit))
	}
	return problems
}

func checkCommitMessageFile(p string) int {
	data, err := os.ReadFile(p)
	if err != nil {
		fmt.Fprintln(os.Stderr, "repocheck:", err)
		return 2
	}
	problems := commitMessageProblems(string(data))
	for _, pr := range problems {
		fmt.Fprintln(os.Stderr, "提交信息：", pr)
	}
	if len(problems) > 0 {
		return 1
	}
	return 0
}

func checkCommitHistory(r *report, root string) {
	out, err := gitOutput(root, "log", "--format=%H%x00%B%x01")
	if err != nil {
		r.fail("读不到提交历史：%v", err)
		return
	}
	n := 0
	for _, rec := range strings.Split(out, "\x01") {
		rec = strings.TrimLeft(rec, "\n")
		sha, msg, ok := strings.Cut(rec, "\x00")
		if !ok {
			continue
		}
		n++
		for _, pr := range commitMessageProblems(msg) {
			r.fail("提交 %.12s:%s", sha, pr)
		}
	}
	r.note("提交信息 %d 条，已核对", n)
}

// ---- 钩子与许可汇总 ---------------------------------------------------------

func installGitHooks(root string) error {
	common, err := gitOutput(root, "rev-parse", "--git-common-dir")
	if err != nil {
		return err
	}
	dir := strings.TrimSpace(common)
	if !filepath.IsAbs(dir) {
		dir = filepath.Join(root, dir)
	}
	for _, name := range []string{"pre-commit", "commit-msg"} {
		src, err := os.ReadFile(filepath.Join(root, ".githooks", name))
		if err != nil {
			return err
		}
		dst := filepath.Join(dir, "hooks", name)
		if err := os.WriteFile(dst, src, 0o755); err != nil {
			return err
		}
		fmt.Println("repocheck: 已安装", dst)
	}
	return nil
}

func writeGoNotices(root, out string) error {
	cmd := exec.Command("go", "list", "-deps", "-f", "{{with .Module}}{{.Path}}\t{{.Version}}\t{{.Dir}}{{end}}", "./cmd/wayfinder")
	cmd.Dir = root
	cmd.Env = append(os.Environ(), "GOOS=linux", "GOARCH=amd64", "CGO_ENABLED=0")
	raw, err := cmd.Output()
	if err != nil {
		return fmt.Errorf("go list: %w", err)
	}
	seen := map[string]bool{}
	var b strings.Builder
	b.WriteString("# 面板二进制链接的 Go 模块许可\n\n由 `go run ./tools/repocheck -go-notices` 生成。\n")
	lines := strings.Split(strings.TrimSpace(string(raw)), "\n")
	sort.Strings(lines)
	for _, l := range lines {
		parts := strings.SplitN(l, "\t", 3)
		if len(parts) != 3 || parts[1] == "" || seen[parts[0]] {
			continue
		}
		seen[parts[0]] = true
		fmt.Fprintf(&b, "\n## %s %s\n", parts[0], parts[1])
		entries, _ := os.ReadDir(parts[2])
		for _, e := range entries {
			n := strings.ToUpper(e.Name())
			if e.IsDir() || !(strings.HasPrefix(n, "LICENSE") || strings.HasPrefix(n, "LICENCE") || strings.HasPrefix(n, "COPYING") || strings.HasPrefix(n, "NOTICE")) {
				continue
			}
			text, err := os.ReadFile(filepath.Join(parts[2], e.Name()))
			if err != nil {
				return err
			}
			fmt.Fprintf(&b, "\n### %s\n\n```\n%s\n```\n", e.Name(), strings.TrimSpace(string(text)))
		}
	}
	return os.WriteFile(out, []byte(b.String()), 0o644)
}
