package migrate

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	"wayfinder/internal/model"
	"wayfinder/internal/ports"
	"wayfinder/internal/settings"
)

const commandName = "migrate-legacy"

// codeBusy 目标数据目录正被运行中的面板使用(不是 model.ErrorCode,命令契约单独定的结果码)。
const codeBusy = "busy"

const usageText = `用法：wayfinder migrate-legacy [--data 目标数据目录] <旧数据目录或数据库文件> [--dry-run] [--force] [--report 文件]
      wayfinder migrate-legacy [--data 目标数据目录] -- --from <旧数据目录或数据库文件> [--dry-run] [--force] [--report 文件]
  --dry-run      只读取旧数据，列出将迁移与不迁移的条目，什么都不写（合并与改名按全新安装的出厂设置预演）
  --force        目标里已有订阅或自建节点组时仍然迁移：旧数据里有订阅时换掉目标里的全部订阅，有节点组时
                 换掉目标里的自建节点组，出口是被删节点组或原订阅里节点的自建分流条目一并删除，删除的对象逐条列出；
                 其余分流条目与设置保持原样。保留下来的设置仍引用被删的订阅、节点组或原订阅里的节点时
                 拒绝迁移
  --report 文件  另写一份 JSON 报告（不含敏感值）
只读旧数据，不改动旧安装。标准输出的最后一行是 RESULT ok dryRun=<0|1> migrated=<n> skipped=<m>
或 RESULT fail <错误码>；退出码 0 成功，1 失败，2 用法错误。`

func init() {
	ports.RegisterCommand(ports.Command{
		Name:    commandName,
		Summary: "从旧版面板迁移订阅与设置（只读旧数据；--dry-run 只列出不写入）",
		Run: func(ctx context.Context, env *ports.Env, args []string) error {
			// 退出码 2(用法错误)无法经返回值交给 main,这里直接退出;原因已写到标准错误。
			if code := defaultRunner().run(ctx, env, args); code != 0 {
				os.Exit(code)
			}
			return nil
		},
	})
}

// runner 执行一次 migrate-legacy;测试替换存储与进程检查。
type runner struct {
	stdout, stderr io.Writer
	openStore      func(dataDir string) (settings.Store, error)
	busy           func(dataDir string) (int, error)
}

func defaultRunner() *runner {
	return &runner{stdout: os.Stdout, stderr: os.Stderr, openStore: settings.Open, busy: busyPanel}
}

type options struct {
	from   string
	dryRun bool
	force  bool
	report string
}

var errHelp = errors.New("help")

// globalFlags cmd/wayfinder 自己的参数,只能写在旧数据路径之前。
var globalFlags = []string{"listen", "data", "run", "kernel-bin"}

// readArgs 读取子命令参数:旧数据路径是第一个位置参数(也可写成 --from 路径),其余参数前后不限。
func readArgs(args []string) (options, error) {
	var o options
	fs := flag.NewFlagSet(commandName, flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	fs.StringVar(&o.from, "from", "", "")
	fs.BoolVar(&o.dryRun, "dry-run", false, "")
	fs.BoolVar(&o.force, "force", false, "")
	fs.StringVar(&o.report, "report", "", "")
	// cmd/wayfinder 自己的 FlagSet 已经吃掉主参数后的首个「--」,所以这里收到的既可能是
	// 「<路径> --dry-run」,也可能是「--from <路径> --dry-run」。独立的「--」当分隔符跳过。
	var positional []string
	for rest := args; len(rest) > 0; {
		if a := rest[0]; a == "--" {
			rest = rest[1:]
			continue
		} else if a == "" || a == "-" || a[0] != '-' {
			positional, rest = append(positional, a), rest[1:]
			continue
		}
		if err := fs.Parse(rest); err != nil {
			if errors.Is(err, flag.ErrHelp) {
				return o, errHelp
			}
			for _, g := range globalFlags {
				if strings.HasSuffix(err.Error(), " -"+g) {
					return o, fmt.Errorf("参数 --%s 要写在旧数据路径之前（紧跟子命令名）", g)
				}
			}
			return o, fmt.Errorf("参数有误（%v）", err)
		}
		rest = fs.Args()
	}
	switch {
	case o.from != "" && len(positional) > 0:
		return o, errors.New("旧数据路径只能给一个（位置参数与 --from 二选一）")
	case len(positional) > 1:
		return o, fmt.Errorf("多余的参数 %q", positional[1])
	case o.from == "" && len(positional) == 0:
		return o, errors.New("缺少旧数据目录或数据库文件")
	}
	if o.from == "" {
		o.from = positional[0]
	}
	return o, nil
}

// checkReportPath 报告文件不能写进旧数据所在的目录(不改动旧安装),上级目录须已存在。
func checkReportPath(report, from string) error {
	abs, err := filepath.Abs(report)
	if err != nil {
		return err
	}
	parent := filepath.Dir(abs)
	st, err := os.Stat(parent)
	if err != nil || !st.IsDir() {
		return fmt.Errorf("报告文件的目录 %s 不存在", parent)
	}
	legacy, err := filepath.Abs(from)
	if err != nil {
		return err
	}
	if lst, err := os.Stat(legacy); err == nil && !lst.IsDir() {
		legacy = filepath.Dir(legacy)
	}
	inside := func(dir string) bool {
		rel, err := filepath.Rel(legacy, dir)
		return err == nil && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator))
	}
	same := false
	if lst, err := os.Stat(legacy); err == nil {
		same = os.SameFile(lst, st)
	}
	if inside(parent) || same {
		return errors.New("报告文件不能写在旧数据所在的目录里（迁移不改动旧安装）")
	}
	return nil
}

func (r *runner) usage(err error) int {
	fmt.Fprintf(r.stderr, "wayfinder %s：%v\n%s\n", commandName, err, usageText)
	fmt.Fprintf(r.stdout, "RESULT fail %s\n", model.CodeBadRequest)
	return 2
}

func (r *runner) run(ctx context.Context, env *ports.Env, args []string) int {
	opts, err := readArgs(args)
	switch {
	case errors.Is(err, errHelp):
		fmt.Fprintln(r.stdout, usageText)
		return 0
	case err != nil:
		return r.usage(err)
	}
	if opts.report != "" {
		if err := checkReportPath(opts.report, opts.from); err != nil {
			return r.usage(err)
		}
	}

	src, err := locate(opts.from)
	if err != nil {
		return r.failed(opts, nil, nil, err)
	}
	p := build(src)
	fmt.Fprintln(r.stdout, describeSource(src))
	if opts.dryRun {
		fmt.Fprintln(r.stdout, "演练模式（--dry-run）：只读取旧数据，不写入任何设置；合并与改名按全新安装的出厂设置预演。")
		// 在出厂设置的副本上预演写入,把合并出厂组、重名改名等说明补到条目上;不打开目标数据,目标里已有的设置不在其中。
		preview := settings.NewDefault()
		preview.Groups = factoryGroups()
		if res, err := p.apply(preview, false); err == nil {
			p.record(res)
		}
		return r.succeeded(opts, src, p, false)
	}

	dataDir := env.Paths.DataDir
	if pid, err := r.busy(dataDir); err != nil {
		fmt.Fprintf(r.stderr, "wayfinder %s：无法确认目标数据目录是否正被面板使用（%v），继续迁移\n", commandName, err)
	} else if pid != 0 {
		return r.failed(opts, src, p, &busyError{dataDir: dataDir, pid: pid})
	}
	store, err := r.openStore(dataDir)
	if err != nil {
		return r.failed(opts, src, p, err)
	}
	var res *applied
	_, err = store.Update(ctx, func(doc *settings.Document) error {
		var err error
		res, err = p.apply(doc, opts.force)
		return err
	})
	// conflict 时 res 列出加 --force 将删除的对象,同样逐条输出。
	p.record(res)
	if err != nil {
		return r.failed(opts, src, p, err)
	}
	return r.succeeded(opts, src, p, true)
}

type busyError struct {
	dataDir string
	pid     int
}

func (e *busyError) Error() string {
	return fmt.Sprintf("目标数据目录 %s 正被运行中的面板（进程 %d）使用，请先停止面板（/etc/init.d/wayfinder stop）再迁移", e.dataDir, e.pid)
}

// resultCode 失败时 RESULT 行的结果码与给人看的原因。
func resultCode(err error) (string, string) {
	var be *busyError
	if errors.As(err, &be) {
		return codeBusy, be.Error()
	}
	var me *model.Error
	if errors.As(err, &me) {
		return string(me.Code), me.Message
	}
	return string(model.CodeInternal), err.Error()
}

// succeeded written 为 true 表示已写入设置(否则是 dry-run)。
func (r *runner) succeeded(opts options, src *legacySource, p *plan, written bool) int {
	r.printItems(p, written)
	m, s, _ := p.counts()
	r.writeReport(opts, src, p, "", "")
	dry := 0
	if opts.dryRun {
		dry = 1
	}
	fmt.Fprintf(r.stdout, "RESULT ok dryRun=%d migrated=%d skipped=%d\n", dry, m, s)
	return 0
}

func (r *runner) failed(opts options, src *legacySource, p *plan, err error) int {
	code, msg := resultCode(err)
	if p != nil {
		r.printItems(p, false)
		fmt.Fprintln(r.stdout, "没有写入任何设置。")
	}
	fmt.Fprintf(r.stderr, "wayfinder %s：%s\n", commandName, msg)
	r.writeReport(opts, src, p, code, msg)
	fmt.Fprintf(r.stdout, "RESULT fail %s\n", code)
	return 1
}

// orderedItems 依次是已迁移、删除、未迁移、需要手动处理的条目,同一类内保持原顺序。
func orderedItems(p *plan) []Item {
	out := make([]Item, 0, len(p.items))
	for _, in := range []func(Item) bool{
		func(it Item) bool { return it.Status == statusMigrated },
		func(it Item) bool { return it.Status == statusRemoved },
		func(it Item) bool { return it.Status == statusSkipped && !it.Manual },
		func(it Item) bool { return it.Status == statusSkipped && it.Manual },
	} {
		for _, it := range p.items {
			if in(it) {
				out = append(out, it)
			}
		}
	}
	return out
}

// printItems 逐条列出:「已迁移 名称(说明)」「已删除 名称(原因)」「未迁移 名称:原因」与「需要手动处理 名称:原因」;
// 同一类的界面偏好合成一行。没有写入时(dry-run 或失败)写「将迁移」「将删除」。
func (r *runner) printItems(p *plan, written bool) {
	done, gone := "将迁移", "将删除"
	if written {
		done, gone = "已迁移", "已删除"
	}
	type bucket struct {
		reason string
		names  []string
	}
	var order []string
	buckets := map[string]*bucket{}
	var manualItems []Item
	for _, it := range orderedItems(p) {
		switch {
		case it.Status == statusMigrated && it.Reason == "":
			fmt.Fprintf(r.stdout, "%s %s\n", done, it.Name)
		case it.Status == statusMigrated:
			fmt.Fprintf(r.stdout, "%s %s（%s）\n", done, it.Name, it.Reason)
		case it.Status == statusRemoved:
			fmt.Fprintf(r.stdout, "%s %s（%s）\n", gone, it.Name, it.Reason)
		case it.Manual:
			manualItems = append(manualItems, it)
		case it.bucket != "":
			bk, ok := buckets[it.bucket]
			if !ok {
				bk = &bucket{reason: it.Reason}
				buckets[it.bucket] = bk
				order = append(order, it.bucket)
			}
			bk.names = append(bk.names, it.short)
		default:
			fmt.Fprintf(r.stdout, "未迁移 %s：%s\n", it.Name, it.Reason)
		}
	}
	for _, name := range order {
		bk := buckets[name]
		fmt.Fprintf(r.stdout, "未迁移 %s %d 项（%s）：%s\n", name, len(bk.names), listNames(bk.names, 6), bk.reason)
	}
	// 需要手动处理的放在最后,紧挨着合计,最显眼。
	for _, it := range manualItems {
		fmt.Fprintf(r.stdout, "需要手动处理 %s：%s\n", it.Name, it.Reason)
	}
	m, s, d := p.counts()
	manual := ""
	if n := p.manualCount(); n > 0 {
		manual = fmt.Sprintf("（其中需要手动处理 %d 项）", n)
	}
	if d > 0 {
		fmt.Fprintf(r.stdout, "合计：%s %d 项，未迁移 %d 项%s，%s目标里原有的 %d 项。\n", done, m, s, manual, gone, d)
		return
	}
	fmt.Fprintf(r.stdout, "合计：%s %d 项，未迁移 %d 项%s。\n", done, m, s, manual)
}

// reportFile --report 写出的 JSON 报告。
type reportFile struct {
	Source   string `json:"source"`
	Table    string `json:"table,omitempty"`
	DryRun   bool   `json:"dryRun"`
	Result   string `json:"result"`
	Code     string `json:"code,omitempty"`
	Message  string `json:"message,omitempty"`
	Migrated int    `json:"migrated"`
	Skipped  int    `json:"skipped"`
	// Manual 需要手动处理的条目数(计在 Skipped 里),逐条见 Items 里 manual 为 true 的条目。
	Manual int `json:"manual,omitempty"`
	// Removed 目标里被删除(失败时为将被删除)的对象数,逐条见 Items 里 status 为 removed 的条目。
	Removed int    `json:"removed,omitempty"`
	Items   []Item `json:"items"`
}

func (r *runner) writeReport(opts options, src *legacySource, p *plan, code, msg string) {
	if opts.report == "" {
		return
	}
	rep := reportFile{Source: opts.from, DryRun: opts.dryRun, Result: "ok", Code: code, Message: msg, Items: []Item{}}
	if code != "" {
		rep.Result = "fail"
	}
	if src != nil {
		rep.Source, rep.Table = src.path, src.table
	}
	if p != nil {
		rep.Items = orderedItems(p)
		rep.Migrated, rep.Skipped, rep.Removed = p.counts()
		rep.Manual = p.manualCount()
	}
	raw, err := json.MarshalIndent(rep, "", "  ")
	if err == nil {
		err = os.WriteFile(opts.report, append(raw, '\n'), 0o600)
	}
	if err != nil {
		fmt.Fprintf(r.stderr, "wayfinder %s：报告文件写不出（%v）\n", commandName, err)
	}
}
