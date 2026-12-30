// Command apigen 从 apiregistry 的接口清单与 model / settings 类型生成前端 TypeScript:
//
//	web/src/api/generated/types.ts      全部接口用到的类型(含枚举与字段说明)
//	web/src/api/generated/endpoints.ts  接口元数据与带类型的调用函数
//
// 用法(在仓库任意位置):
//
//	go run ./tools/apigen          生成并写入
//	go run ./tools/apigen -check   只比较;与仓库里的文件不一致时以退出码 1 结束(门禁用)
//
// 生成结果属于契约文件,不得手改;Go 类型变更后重新生成,同步 contracts.lock 并一并提交。
package main

import (
	"bytes"
	"encoding/json"
	"flag"
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"reflect"
	"regexp"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"

	"wayfinder/internal/apiregistry"
	"wayfinder/internal/model"
	"wayfinder/internal/settings"
)

const header = "// 本文件由 tools/apigen 生成，请勿手改（go run ./tools/apigen）。\n// 契约文件：改动需同步 contracts.lock。\n"

func main() {
	check := flag.Bool("check", false, "只比较生成结果与仓库文件，不一致时退出码 1")
	flag.Parse()
	root, err := repoRoot()
	if err != nil {
		fail(err)
	}
	docs, err := parseDocs(root, "internal/model", "internal/settings", "internal/strictchecks")
	if err != nil {
		fail(err)
	}
	g := &gen{docs: docs, emitted: map[reflect.Type]bool{}, names: map[string]reflect.Type{}}
	eps := apiregistry.Endpoints()
	for _, ep := range eps {
		g.need(ep.Request)
		g.need(ep.Response)
	}
	// 接口清单里引用不到、但前端要用的类型:错误的 detail、事件数据与其取值。
	for _, t := range []reflect.Type{
		reflect.TypeFor[model.ErrorBody](), reflect.TypeFor[model.StreamMessage](),
		reflect.TypeFor[model.RetryDetail](), reflect.TypeFor[model.ConflictDetail](),
		reflect.TypeFor[model.NotImplementedDetail](), reflect.TypeFor[model.KernelRejectedDetail](),
		reflect.TypeFor[model.FieldDetail](), reflect.TypeFor[model.TraceNoteParam](),
		reflect.TypeFor[model.SettingsChange](), reflect.TypeFor[settings.Section](), reflect.TypeFor[model.ShareFormat](),
	} {
		g.need(t)
	}
	types := g.typesFile()
	endpoints := g.endpointsFile(eps)

	outDir := filepath.Join(root, "web", "src", "api", "generated")
	files := map[string][]byte{
		filepath.Join(outDir, "types.ts"):     types,
		filepath.Join(outDir, "endpoints.ts"): endpoints,
	}
	if *check {
		stale := false
		for path, want := range files {
			have, err := os.ReadFile(path)
			if err != nil || !bytes.Equal(have, want) {
				rel, _ := filepath.Rel(root, path)
				fmt.Fprintf(os.Stderr, "apigen: %s 与 Go 类型不一致，请执行 go run ./tools/apigen 后提交\n", filepath.ToSlash(rel))
				stale = true
			}
		}
		if stale {
			os.Exit(1)
		}
		fmt.Println("apigen: 前端类型与接口清单一致")
		return
	}
	if err := os.MkdirAll(outDir, 0o755); err != nil {
		fail(err)
	}
	for path, data := range files {
		if err := os.WriteFile(path, data, 0o644); err != nil {
			fail(err)
		}
	}
	fmt.Println("apigen: 已生成 web/src/api/generated/types.ts 与 endpoints.ts")
}

func fail(err error) {
	fmt.Fprintln(os.Stderr, "apigen:", err)
	os.Exit(2)
}

func repoRoot() (string, error) {
	dir, err := os.Getwd()
	if err != nil {
		return "", err
	}
	for {
		if _, err := os.Stat(filepath.Join(dir, "go.mod")); err == nil {
			return dir, nil
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			return "", fmt.Errorf("go.mod not found")
		}
		dir = parent
	}
}

// ---- Go 源码里的说明 ---------------------------------------------------------

type enumValue struct{ value, doc string }

type docSet struct {
	types   map[string]string      // "pkg.Type" → 说明
	fields  map[string]string      // "pkg.Type.Field" → 说明
	enums   map[string][]enumValue // "pkg.Type" → 取值说明
	aliases map[string]string      // "pkg.Alias" → "pkg.Target"
	order   []string               // 别名出现顺序
}

func parseDocs(root string, dirs ...string) (*docSet, error) {
	ds := &docSet{types: map[string]string{}, fields: map[string]string{}, enums: map[string][]enumValue{}, aliases: map[string]string{}}
	for _, dir := range dirs {
		pkg := filepath.Base(dir)
		matches, err := filepath.Glob(filepath.Join(root, dir, "*.go"))
		if err != nil {
			return nil, err
		}
		sort.Strings(matches)
		for _, path := range matches {
			if strings.HasSuffix(path, "_test.go") {
				continue
			}
			f, err := parser.ParseFile(token.NewFileSet(), path, nil, parser.ParseComments)
			if err != nil {
				return nil, err
			}
			for _, decl := range f.Decls {
				gd, ok := decl.(*ast.GenDecl)
				if !ok {
					continue
				}
				switch gd.Tok {
				case token.TYPE:
					for _, spec := range gd.Specs {
						ts := spec.(*ast.TypeSpec)
						key := pkg + "." + ts.Name.Name
						doc := text(ts.Doc)
						if doc == "" && len(gd.Specs) == 1 {
							doc = text(gd.Doc)
						}
						ds.types[key] = doc
						if ts.Assign != 0 {
							if id, ok := ts.Type.(*ast.Ident); ok {
								ds.aliases[key] = pkg + "." + id.Name
								ds.order = append(ds.order, key)
							}
						}
						if st, ok := ts.Type.(*ast.StructType); ok {
							for _, fld := range st.Fields.List {
								d := text(fld.Doc)
								if d == "" {
									d = text(fld.Comment)
								}
								for _, n := range fld.Names {
									ds.fields[key+"."+n.Name] = d
								}
							}
						}
					}
				case token.CONST:
					for _, spec := range gd.Specs {
						vs := spec.(*ast.ValueSpec)
						id, ok := vs.Type.(*ast.Ident)
						if !ok || len(vs.Values) != 1 {
							continue
						}
						lit, ok := vs.Values[0].(*ast.BasicLit)
						if !ok || lit.Kind != token.STRING {
							continue
						}
						v, _ := strconv.Unquote(lit.Value)
						d := text(vs.Comment)
						if d == "" {
							d = text(vs.Doc)
						}
						key := pkg + "." + id.Name
						ds.enums[key] = append(ds.enums[key], enumValue{v, d})
					}
				}
			}
		}
	}
	return ds, nil
}

func text(cg *ast.CommentGroup) string {
	if cg == nil {
		return ""
	}
	return strings.TrimSpace(cg.Text())
}

// ---- 类型生成 ---------------------------------------------------------------

var (
	timeType  = reflect.TypeFor[time.Time]()
	rawType   = reflect.TypeFor[json.RawMessage]()
	enumIface = reflect.TypeFor[interface{ EnumValues() []string }]()
	anyType   = reflect.TypeFor[any]()
	// renames Go 类型名 → 前端类型名:settings 的分部加 Settings 后缀,model.Error 避开浏览器全局 Error。
	renames = map[string]string{
		"settings.Panel": "PanelSettings", "settings.Kernel": "KernelSettings", "settings.Probe": "ProbeSettings",
		"settings.DNS": "DNSSettings", "settings.TProxy": "TProxySettings", "settings.Routing": "RoutingSettings",
		"settings.Auth": "AuthSettings", "settings.Document": "SettingsDocument", "settings.Section": "SettingsSection",
		// 与浏览器全局类型同名的改名:Error、Event、Node。
		"strictchecks.Run": "StrictCheckRun", "strictchecks.Report": "StrictCheckReport", "strictchecks.Observation": "StrictCheckObservation",
		"strictchecks.Source": "StrictCheckSource", "strictchecks.State": "StrictCheckState", "strictchecks.Environment": "StrictCheckEnvironment", "strictchecks.Status": "StrictCheckStatus",
		"model.Error": "ErrorInfo", "model.Event": "PanelEvent", "model.Node": "ProxyNode",
	}
	pathParamRE = regexp.MustCompile(`\{([a-zA-Z]+)\}`)
	// leadingIdentRE 去掉 Go 说明开头的标识符(如 "NodeProbe 最近一次…"、"Created / Replaced 热替换…")。
	leadingIdentRE = regexp.MustCompile(`^[A-Z][A-Za-z0-9]*(?:\s*/\s*[A-Z][A-Za-z0-9]*)*\s+`)
)

// tsDoc 把 Go 说明转成前端说明:说明以 goName 开头时去掉开头的标识符。
func tsDoc(goName, doc string) string {
	if strings.HasPrefix(doc, goName+" ") || strings.HasPrefix(doc, goName+"/") || strings.HasPrefix(doc, goName+" /") {
		return leadingIdentRE.ReplaceAllString(doc, "")
	}
	return doc
}

type gen struct {
	docs    *docSet
	emitted map[reflect.Type]bool
	queue   []reflect.Type
	names   map[string]reflect.Type
}

func pkgOf(t reflect.Type) string { return filepath.Base(t.PkgPath()) }

func (g *gen) tsName(t reflect.Type) string {
	if n, ok := renames[pkgOf(t)+"."+t.Name()]; ok {
		return n
	}
	return t.Name()
}

// need 把一个类型(及其引用的命名类型)排进生成队列。
func (g *gen) need(t reflect.Type) {
	if t == nil {
		return
	}
	switch {
	case t == timeType || t == rawType || t == anyType:
		return
	case t.Kind() == reflect.Pointer || t.Kind() == reflect.Slice || t.Kind() == reflect.Array:
		g.need(t.Elem())
		return
	case t.Kind() == reflect.Map:
		g.need(t.Key())
		g.need(t.Elem())
		return
	}
	if t.Name() == "" || t.PkgPath() == "" || g.emitted[t] {
		return
	}
	if t.Kind() != reflect.Struct && !t.Implements(enumIface) {
		return
	}
	name := g.tsName(t)
	if prev, dup := g.names[name]; dup && prev != t {
		fail(fmt.Errorf("TypeScript name %s used by both %s and %s", name, prev, t))
	}
	g.names[name] = t
	g.emitted[t] = true
	g.queue = append(g.queue, t)
	if t.Kind() == reflect.Struct {
		for i := 0; i < t.NumField(); i++ {
			if f := t.Field(i); f.IsExported() {
				g.need(f.Type)
			}
		}
	}
}

func (g *gen) tsType(t reflect.Type) string {
	switch {
	case t == timeType:
		return "string"
	case t == rawType || t == anyType:
		return "unknown"
	}
	switch t.Kind() {
	case reflect.Pointer:
		return g.tsType(t.Elem())
	case reflect.Slice, reflect.Array:
		inner := g.tsType(t.Elem())
		if strings.Contains(inner, " ") {
			inner = "(" + inner + ")"
		}
		return inner + "[]"
	case reflect.Map:
		k := "string"
		if t.Key().Implements(enumIface) {
			return "Partial<Record<" + g.tsName(t.Key()) + ", " + g.tsType(t.Elem()) + ">>"
		}
		return "Record<" + k + ", " + g.tsType(t.Elem()) + ">"
	case reflect.Interface:
		return "unknown"
	case reflect.Bool:
		return "boolean"
	case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64,
		reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64,
		reflect.Float32, reflect.Float64:
		return "number"
	case reflect.String:
		if t.Name() != "" && t.Implements(enumIface) {
			return g.tsName(t)
		}
		return "string"
	case reflect.Struct:
		return g.tsName(t)
	}
	fail(fmt.Errorf("unsupported type %s", t))
	return ""
}

func jsdoc(b *strings.Builder, indent, doc string) {
	if doc == "" {
		return
	}
	lines := strings.Split(doc, "\n")
	if len(lines) == 1 {
		fmt.Fprintf(b, "%s/** %s */\n", indent, lines[0])
		return
	}
	fmt.Fprintf(b, "%s/**\n", indent)
	for _, l := range lines {
		if l = strings.TrimRight(l, " "); l == "" {
			fmt.Fprintf(b, "%s *\n", indent)
		} else {
			fmt.Fprintf(b, "%s * %s\n", indent, l)
		}
	}
	fmt.Fprintf(b, "%s */\n", indent)
}

func (g *gen) typesFile() []byte {
	var b strings.Builder
	b.WriteString(header)
	b.WriteString("/* eslint-disable */\n\n")
	sorted := slices.Clone(g.queue)
	sort.SliceStable(sorted, func(i, j int) bool { return g.tsName(sorted[i]) < g.tsName(sorted[j]) })
	for _, t := range sorted {
		key := pkgOf(t) + "." + t.Name()
		if t.Kind() == reflect.String {
			vals := reflect.Zero(t).Interface().(interface{ EnumValues() []string }).EnumValues()
			doc := tsDoc(t.Name(), g.docs.types[key])
			var notes []string
			for _, ev := range g.docs.enums[key] {
				if ev.doc != "" && slices.Contains(vals, ev.value) {
					notes = append(notes, "- `"+ev.value+"`:"+ev.doc)
				}
			}
			if len(notes) > 0 {
				doc = strings.TrimSpace(doc + "\n\n" + strings.Join(notes, "\n"))
			}
			jsdoc(&b, "", doc)
			quoted := make([]string, len(vals))
			for i, v := range vals {
				quoted[i] = "'" + v + "'"
			}
			name := g.tsName(t)
			fmt.Fprintf(&b, "export type %s = %s\n", name, strings.Join(quoted, " | "))
			fmt.Fprintf(&b, "export const %sValues: readonly %s[] = [%s] as const\n\n", lowerFirst(name), name, strings.Join(quoted, ", "))
			continue
		}
		jsdoc(&b, "", tsDoc(t.Name(), g.docs.types[key]))
		fmt.Fprintf(&b, "export interface %s {\n", g.tsName(t))
		g.fields(&b, t, key)
		b.WriteString("}\n\n")
	}
	for _, alias := range g.docs.order {
		target := g.docs.aliases[alias]
		var tt reflect.Type
		for _, t := range g.queue {
			if pkgOf(t)+"."+t.Name() == target {
				tt = t
			}
		}
		if tt == nil {
			continue
		}
		aliasName := strings.SplitN(alias, ".", 2)[1]
		jsdoc(&b, "", tsDoc(aliasName, g.docs.types[alias]))
		fmt.Fprintf(&b, "export type %s = %s\n\n", aliasName, g.tsName(tt))
	}
	return []byte(strings.TrimRight(b.String(), "\n") + "\n")
}

func (g *gen) fields(b *strings.Builder, t reflect.Type, key string) {
	for i := 0; i < t.NumField(); i++ {
		f := t.Field(i)
		if !f.IsExported() {
			continue
		}
		tag := f.Tag.Get("json")
		if tag == "-" {
			continue
		}
		parts := strings.Split(tag, ",")
		name := parts[0]
		if name == "" {
			name = f.Name
		}
		optional := slices.Contains(parts[1:], "omitempty") || slices.Contains(parts[1:], "omitzero")
		typ := g.tsType(f.Type)
		if f.Type.Kind() == reflect.Pointer && !optional {
			typ += " | null"
		}
		doc := tsDoc(f.Name, g.docs.fields[key+"."+f.Name])
		if f.Tag.Get("wf") == "secret" {
			doc = strings.TrimSpace(doc + "\n敏感值：接口响应里为空或占位值。")
		}
		jsdoc(b, "  ", doc)
		q := ""
		if optional {
			q = "?"
		}
		fmt.Fprintf(b, "  %s%s: %s\n", name, q, typ)
	}
}

func lowerFirst(s string) string {
	if s == "" {
		return s
	}
	// 连续大写前缀整体小写:DNSResolverKind → dnsResolverKind
	r := []rune(s)
	i := 0
	for i < len(r) && r[i] >= 'A' && r[i] <= 'Z' {
		i++
	}
	if i > 1 && i < len(r) {
		i--
	}
	return strings.ToLower(string(r[:i])) + string(r[i:])
}

// ---- 接口生成 ---------------------------------------------------------------

var typeNameRE = regexp.MustCompile(`\b([A-Z][A-Za-z0-9]*)\b`)

func (g *gen) ref(t reflect.Type) string {
	if t == nil {
		return "void"
	}
	s := g.tsType(t)
	// 命名类型前加命名空间前缀 T.
	return typeNameRE.ReplaceAllStringFunc(s, func(name string) string {
		switch name {
		case "Record", "Partial":
			return name
		}
		return "T." + name
	})
}

func (g *gen) endpointsFile(eps []apiregistry.Endpoint) []byte {
	var b strings.Builder
	b.WriteString(header)
	b.WriteString("/* eslint-disable */\n")
	b.WriteString("import { request, openStream, type StreamHandle, type StreamHandlers } from '../http'\n")
	b.WriteString("import type * as T from './types'\n\n")
	b.WriteString("export type Access = 'public' | 'protected'\n")
	b.WriteString("export interface EndpointMeta {\n  method: 'GET' | 'POST' | 'PUT' | 'PATCH' | 'DELETE'\n  path: string\n  absolute: boolean\n  access: Access\n  stream: boolean\n  summary: string\n}\n\n")
	b.WriteString("/** 接口清单（与后端 apiregistry 一致）。 */\nexport const endpoints = {\n")
	for _, ep := range eps {
		access := "protected"
		if ep.Access == apiregistry.Public {
			access = "public"
		}
		fmt.Fprintf(&b, "  %s: { method: '%s', path: '%s', absolute: %t, access: '%s', stream: %t, summary: %s },\n",
			ep.ID, ep.Method, ep.Path, ep.Absolute, access, ep.Stream, strconv.Quote(ep.Summary))
	}
	b.WriteString("} as const satisfies Record<string, EndpointMeta>\n\n")
	b.WriteString("export type EndpointId = keyof typeof endpoints\n\n")

	for _, ep := range eps {
		if ep.Raw || ep.Absolute {
			continue // 给其他设备用的地址,前端不调用
		}
		params := pathParamRE.FindAllStringSubmatch(ep.Path, -1)
		var args []string
		for _, p := range params {
			args = append(args, p[1]+": string")
		}
		path := "'" + ep.Path + "'"
		if len(params) > 0 {
			path = "`" + pathParamRE.ReplaceAllStringFunc(ep.Path, func(m string) string {
				return "${encodeURIComponent(" + m[1:len(m)-1] + ")}"
			}) + "`"
		}
		query := ""
		if len(ep.Query) > 0 {
			var qs []string
			for _, q := range ep.Query {
				typ := q.Type
				if typ != "string" && typ != "number" && typ != "boolean" {
					typ = "T." + typ
				}
				qs = append(qs, q.Name+"?: "+typ)
			}
			query = "{ " + strings.Join(qs, "; ") + " }"
		}
		doc := ep.Summary
		for _, q := range ep.Query {
			doc += "\n@param query." + q.Name + " " + q.Doc
		}
		jsdoc(&b, "", doc)
		if ep.Stream {
			if query != "" {
				args = append(args, "handlers: StreamHandlers<"+g.ref(ep.Response)+">", "query?: "+query)
			} else {
				args = append(args, "handlers: StreamHandlers<"+g.ref(ep.Response)+">")
			}
			q := "undefined"
			if query != "" {
				q = "query"
			}
			fmt.Fprintf(&b, "export function %s(%s): StreamHandle {\n  return openStream<%s>(%s, handlers, %s)\n}\n\n",
				ep.ID, strings.Join(args, ", "), g.ref(ep.Response), path, q)
			continue
		}
		var opts []string
		if ep.Request != nil {
			args = append(args, "body: "+g.ref(ep.Request))
			opts = append(opts, "body")
		}
		if query != "" {
			args = append(args, "query?: "+query)
			opts = append(opts, "query")
		}
		if ep.ID == apiregistry.EpStrictCheckStart {
			args = append(args, "review: string")
			opts = append(opts, "review")
		}
		args = append(args, "signal?: AbortSignal")
		opts = append(opts, "signal")
		if ep.LocalCheck {
			status := strconv.Itoa(ep.SuccessStatus())
			if ep.ID == apiregistry.EpStrictCheckStart {
				status = "200, 202"
			}
			opts = append(opts, "redirect: 'error'", "expectedStatuses: ["+status+"]")
		}
		resp := g.ref(ep.Response)
		fmt.Fprintf(&b, "export function %s(%s): Promise<%s> {\n  return request<%s>('%s', %s, { %s })\n}\n\n",
			ep.ID, strings.Join(args, ", "), resp, resp, ep.Method, path, strings.Join(opts, ", "))
	}
	return []byte(strings.TrimRight(b.String(), "\n") + "\n")
}
