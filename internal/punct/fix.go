package punct

import (
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"unicode/utf8"
)

// Fix 按 Hits 改写仓库里写给人看的中文,返回改过的文件数。
// 转义写出来的标点、以及正则写法不改,记在 Uncertain。
func Fix(root string, list []Allow) (int, []Spot) {
	var uncertain []Spot
	n := 0
	replacements := map[string]string{}
	_ = filepath.WalkDir(root, func(path string, d os.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			if skipDir(root, path, d) {
				return filepath.SkipDir
			}
			return nil
		}
		rel, _ := filepath.Rel(root, path)
		rel = filepath.ToSlash(rel)
		if skipFile(rel) {
			return nil
		}
		src, err := os.ReadFile(path)
		if err != nil {
			return nil
		}
		cur := string(src)
		var extra []Spot
		repl := map[string]string{}
		for range 4 {
			next, more, one := rewrite(rel, cur, list)
			extra = append(extra, more...)
			for k, v := range one {
				if _, seen := repl[k]; !seen {
					repl[k] = v
				}
			}
			if next == cur {
				break
			}
			cur = next
		}
		uncertain = append(uncertain, extra...)
		for k, v := range repl {
			replacements[k] = v
		}
		if cur == string(src) {
			return nil
		}
		if err := os.WriteFile(path, []byte(cur), d.Type().Perm()); err != nil {
			uncertain = append(uncertain, Spot{File: rel, Reason: "写不回去"})
			return nil
		}
		n++
		return nil
	})
	n += rewriteTests(root, replacements, &uncertain)
	return n, uncertain
}

func rewrite(rel, src string, list []Allow) (string, []Spot, map[string]string) {
	pieces, ok := piecesFor(rel, src)
	if !ok {
		return src, nil, nil
	}
	var uncertain []Spot
	repl := map[string]string{}
	var edits []edit
	for _, p := range pieces {
		if allowed(rel, p.text, list) || isPattern(p.text) {
			continue
		}
		hits := Hits(p.text)
		if len(hits) == 0 {
			continue
		}
		added := 0
		for _, h := range hits {
			h = clipMasked(p, h)
			if h.Index < 0 || h.Index >= len(p.at) || h.Index >= h.End {
				continue
			}
			if !hitIsRaw(p, src, h) {
				uncertain = append(uncertain, Spot{File: rel, Line: lineOf(src, p.at[h.Index]), Kind: p.kind, Text: trim(p.text), Reason: "标点写在转义里"})
				continue
			}
			if bareVarBefore(rel, src, p, h) {
				uncertain = append(uncertain, Spot{File: rel, Line: lineOf(src, p.at[h.Index]), Kind: p.kind, Text: trim(p.text), Reason: "变量名后面紧跟标点，先给变量名加花括号"})
				continue
			}
			end := p.tail
			if h.End < len(p.at) {
				end = p.at[h.End]
			}
			edits = append(edits, edit{at: p.at[h.Index], end: end, insert: h.Insert})
			added++
		}
		if added > 0 && p.kind == "go" && utf8.RuneCountInString(p.text) >= 8 {
			repl[p.text] = stabilize(p.text)
		}
	}
	return applyEdits(src, edits), uncertain, repl
}

func stabilize(s string) string {
	for range 4 {
		next := Apply(s)
		if next == s {
			return s
		}
		s = next
	}
	return s
}

// clipMasked 去掉命中两端被罩住的命令替换。
// 那些字节在原文里是 $(...) ,不能连标点一起删掉。
func clipMasked(p piece, h Hit) Hit {
	rs := []rune(p.text)
	if h.Index < 0 || h.End > len(rs) || h.Index > h.End {
		return h
	}
	for h.Index < h.End && rs[h.Index] == 0 {
		h.Index++
	}
	for h.End > h.Index && rs[h.End-1] == 0 {
		h.End--
	}
	return h
}

// bareVarBefore 报告 shell 脚本双引号里这处要换成全角的标点是不是紧跟在不带花括号的变量后面（$NAME,）。
// 全角标点是多字节字符，区域不是 UTF-8 时有的 shell 会把它的头一个字节读进变量名，所以这种位置不自动改，
// 记进 Uncertain，由人先写成 ${NAME} 再换。单引号里的 $NAME 不展开；PowerShell 按字符读变量名，都不受影响。
// $ 前面连续反斜杠要数个数：奇数个才是把 $ 转义掉。\\$NAME 里反斜杠自己被转义，变量仍会展开，同样不自动改。
func bareVarBefore(rel, src string, p piece, h Hit) bool {
	if p.kind != "script" || strings.HasSuffix(rel, ".ps1") || h.Insert == "" || h.Insert[0] < utf8.RuneSelf {
		return false
	}
	if len(p.at) == 0 || p.at[0] < 1 || src[p.at[0]-1] != '"' {
		return false
	}
	at := p.at[h.Index]
	i := at
	for i > 0 && isWord(rune(src[i-1])) {
		i--
	}
	if i == at || i == 0 || src[i-1] != '$' || isDigit(rune(src[i])) {
		return false
	}
	slashes := 0
	for j := i - 2; j >= 0 && src[j] == '\\'; j-- {
		slashes++
	}
	return slashes%2 == 0
}

func hitIsRaw(p piece, src string, h Hit) bool {
	rs := []rune(p.text)
	if h.End > len(rs) || h.Index > h.End {
		return false
	}
	for i := h.Index; i < h.End; i++ {
		if i >= len(p.at) {
			return false
		}
		next := p.tail
		if i+1 < len(p.at) {
			next = p.at[i+1]
		}
		if p.at[i] < 0 || next > len(src) || next < p.at[i] || src[p.at[i]:next] != string(rs[i]) {
			return false
		}
	}
	return true
}

type edit struct {
	at, end int
	insert  string
}

func applyEdits(src string, edits []edit) string {
	sort.Slice(edits, func(i, j int) bool { return edits[i].at > edits[j].at })
	prev := len(src)
	for _, e := range edits {
		if e.at < 0 || e.end > prev || e.at > e.end {
			continue
		}
		src = src[:e.at] + e.insert + src[e.end:]
		prev = e.at
	}
	return src
}

func spansAreRaw(p piece, src string) bool {
	rs := []rune(p.text)
	if len(rs) != len(p.at) {
		return false
	}
	for i, r := range rs {
		next := p.tail
		if i+1 < len(p.at) {
			next = p.at[i+1]
		}
		if p.at[i] < 0 || next > len(src) || next < p.at[i] {
			return false
		}
		if src[p.at[i]:next] != string(r) {
			return false
		}
	}
	return true
}

func isPattern(text string) bool {
	return strings.Contains(text, "(?")
}

// skipTestLiteral 测试里的样例是程序要读的数据,不是写给人看的句子。
func skipTestLiteral(text string) bool {
	if isPattern(text) || !utf8.ValidString(text) {
		return true
	}
	if strings.Contains(text, `{"`) || strings.Contains(text, `":`) || strings.Contains(text, "{\n") {
		return true
	}
	if strings.Contains(text, "MATCH,") || strings.Contains(text, "proxies:") {
		return true
	}
	return false
}

var formatVerb = regexp.MustCompile(`%(?:[-+#0-9. ]*[a-zA-Z])`)

func hasHanText(s string) bool {
	n := 0
	for _, r := range s {
		if r >= hanMin && r <= hanMax {
			n++
			if n >= 2 {
				return true
			}
		}
	}
	return false
}

// sentencePat 是一句来源。格式动词可以换成测试里填上的具体文字。
type sentencePat struct {
	re  *regexp.Regexp
	lit string
}

func sentencePatterns(root string) []sentencePat {
	var out []sentencePat
	seen := map[string]bool{}
	add := func(text string) {
		if !hasHanText(text) || !strings.ContainsAny(text, "，；：？！（）") {
			return
		}
		pat := patternOf(text)
		if pat == "" || seen[pat] {
			return
		}
		seen[pat] = true
		if strings.Contains(pat, `[\s\S]*?`) {
			re, err := regexp.Compile(pat)
			if err != nil {
				return
			}
			out = append(out, sentencePat{re: re})
			return
		}
		out = append(out, sentencePat{lit: text})
	}
	_ = filepath.WalkDir(root, func(path string, d os.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			if skipDir(root, path, d) {
				return filepath.SkipDir
			}
			return nil
		}
		rel, _ := filepath.Rel(root, path)
		rel = filepath.ToSlash(rel)
		if skipFile(rel) || strings.HasSuffix(rel, "_test.go") {
			return nil
		}
		src, err := os.ReadFile(path)
		if err != nil {
			return nil
		}
		pieces, ok := piecesFor(rel, string(src))
		if !ok {
			return nil
		}
		for _, p := range pieces {
			add(p.text)
		}
		return nil
	})
	return out
}

// patternOf 把来源里的格式动词换成「任意文字」,其余按字面匹配。
func patternOf(src string) string {
	var b strings.Builder
	for i := 0; i < len(src); {
		if src[i] == '%' {
			if loc := formatVerb.FindStringIndex(src[i:]); loc != nil && loc[0] == 0 {
				b.WriteString(`[\s\S]*?`)
				i += loc[1]
				continue
			}
		}
		r, size := utf8.DecodeRuneInString(src[i:])
		b.WriteString(regexp.QuoteMeta(string(r)))
		i += size
	}
	return b.String()
}

// alignMap 把换成全角之后的每个字节对回原文的字节位置。对不齐就返回 false。
func alignMap(old, new string) ([]int, bool) {
	m := make([]int, len(new)+1)
	oi, ni := 0, 0
	for oi < len(old) && ni < len(new) {
		if old[oi] == new[ni] {
			m[ni] = oi
			oi++
			ni++
			continue
		}
		if old[oi] == ' ' || old[oi] == '\t' || old[oi] == '\n' {
			oi++
			continue
		}
		or, osize := utf8.DecodeRuneInString(old[oi:])
		nr, nsize := utf8.DecodeRuneInString(new[ni:])
		full, ok := half[or]
		paren := (or == '(' && nr == '（') || (or == ')' && nr == '）')
		if (ok && full == string(nr)) || paren {
			for k := 0; k < nsize; k++ {
				m[ni+k] = oi
			}
			oi += osize
			ni += nsize
			continue
		}
		return nil, false
	}
	for oi < len(old) && (old[oi] == ' ' || old[oi] == '\t' || old[oi] == '\n') {
		oi++
	}
	if oi != len(old) || ni != len(new) {
		return nil, false
	}
	m[len(new)] = len(old)
	return m, true
}

// projectSentence 只改测试里和来源是同一句的那一段。
func projectSentence(orig, stab string, pats []sentencePat) (string, bool) {
	amap, ok := alignMap(orig, stab)
	if !ok {
		return orig, false
	}
	type sp struct{ ns, ne int }
	var spans []sp
	for _, pat := range pats {
		if pat.re != nil {
			for _, loc := range pat.re.FindAllStringIndex(stab, -1) {
				spans = append(spans, sp{loc[0], loc[1]})
			}
			continue
		}
		for from := 0; ; {
			i := strings.Index(stab[from:], pat.lit)
			if i < 0 {
				break
			}
			i += from
			spans = append(spans, sp{i, i + len(pat.lit)})
			from = i + len(pat.lit)
		}
	}
	sort.Slice(spans, func(i, j int) bool {
		if d := (spans[i].ne - spans[i].ns) - (spans[j].ne - spans[j].ns); d != 0 {
			return d > 0
		}
		return spans[i].ns < spans[j].ns
	})
	var chosen []sp
	for _, cand := range spans {
		if cand.ne <= cand.ns || cand.ne > len(amap)-1 {
			continue
		}
		over := false
		for _, c := range chosen {
			if cand.ns < c.ne && c.ns < cand.ne {
				over = true
				break
			}
		}
		if over {
			continue
		}
		os, oe := amap[cand.ns], amap[cand.ne]
		if os < 0 || oe > len(orig) || os >= oe {
			continue
		}
		if orig[os:oe] == stab[cand.ns:cand.ne] {
			continue
		}
		chosen = append(chosen, cand)
	}
	if len(chosen) == 0 {
		return orig, false
	}
	sort.Slice(chosen, func(i, j int) bool { return chosen[i].ns > chosen[j].ns })
	out := orig
	for _, cand := range chosen {
		os, oe := amap[cand.ns], amap[cand.ne]
		out = out[:os] + stab[cand.ns:cand.ne] + out[oe:]
	}
	return out, true
}

func rewriteTests(root string, repl map[string]string, uncertain *[]Spot) int {
	keys := make([]string, 0, len(repl))
	for k := range repl {
		if len([]rune(k)) >= 8 {
			keys = append(keys, k)
		}
	}
	sort.Slice(keys, func(i, j int) bool { return len(keys[i]) > len(keys[j]) })
	pats := sentencePatterns(root)
	n := 0
	_ = filepath.WalkDir(root, func(path string, d os.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			if skipDir(root, path, d) {
				return filepath.SkipDir
			}
			return nil
		}
		rel, _ := filepath.Rel(root, path)
		rel = filepath.ToSlash(rel)
		if !strings.HasSuffix(rel, "_test.go") || strings.HasPrefix(rel, "kernel/") || strings.HasPrefix(rel, "internal/punct/") {
			return nil
		}
		src, err := os.ReadFile(path)
		if err != nil {
			return nil
		}
		pieces := goPieces(string(src))
		var edits []edit
		for _, p := range pieces {
			if len(p.at) == 0 || skipTestLiteral(p.text) {
				continue
			}
			next := p.text
			for _, k := range keys {
				if strings.Contains(next, k) {
					next = strings.ReplaceAll(next, k, repl[k])
				}
			}
			if next == p.text {
				stab := stabilize(p.text)
				if stab == p.text {
					continue
				}
				raw := true
				for _, h := range Hits(p.text) {
					h = clipMasked(p, h)
					if h.Index >= h.End || !hitIsRaw(p, string(src), h) {
						raw = false
						break
					}
				}
				if !raw {
					continue
				}
				projected, ok := projectSentence(p.text, stab, pats)
				if !ok {
					continue
				}
				next = projected
			}
			if !utf8.ValidString(next) {
				continue
			}
			edits = append(edits, edit{at: p.at[0] - 1, end: p.tail + 1, insert: strconv.Quote(next)})
		}
		out := applyEdits(string(src), edits)
		if out == string(src) {
			return nil
		}
		if err := os.WriteFile(path, []byte(out), d.Type().Perm()); err != nil {
			*uncertain = append(*uncertain, Spot{File: rel, Reason: "测试期望写不回去"})
			return nil
		}
		n++
		return nil
	})
	return n
}
