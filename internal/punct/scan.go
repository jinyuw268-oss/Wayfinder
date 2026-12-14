package punct

import (
	"go/scanner"
	"go/token"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"unicode/utf8"
)

// Spot 是一处还要换的标点。
type Spot struct {
	File   string
	Line   int
	Text   string
	Kind   string
	Reason string
}

// Allow 是仍要留半角的个别句子。
type Allow struct {
	File   string
	Text   string
	Reason string
}

func allowed(file, text string, list []Allow) bool {
	name := filepath.ToSlash(file)
	for _, row := range list {
		if strings.HasSuffix(name, filepath.ToSlash(row.File)) && strings.Contains(text, row.Text) {
			return true
		}
	}
	return false
}

// Scan 找出仓库里写给人看、却还用着半角的中文。
func Scan(root string, list []Allow) []Spot {
	var spots []Spot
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
		pieces, ok := piecesFor(rel, string(src))
		if !ok {
			return nil
		}
		for _, p := range pieces {
			if allowed(rel, p.text, list) || isPattern(p.text) {
				continue
			}
			if idx := mixedParenAt(p.text); idx >= 0 && idx < len(p.at) && p.at[idx] >= 0 {
				spots = append(spots, Spot{
					File: rel, Line: lineOf(string(src), p.at[idx]), Kind: p.kind,
					Text: "括号一全一半 " + trim(strings.ReplaceAll(p.text, "\x00", "")),
				})
			}
			for _, hit := range Hits(p.text) {
				at := -1
				if hit.Index >= 0 && hit.Index < len(p.at) {
					at = p.at[hit.Index]
				}
				if at < 0 {
					continue
				}
				spots = append(spots, Spot{
					File: rel, Line: lineOf(string(src), at), Kind: p.kind,
					Text: trim(strings.ReplaceAll(p.text, "\x00", "")),
				})
				break
			}
		}
		return nil
	})
	return spots
}

type piece struct {
	text string
	at   []int
	tail int
	kind string
}

// piecesFor 按文件类型取出要查的文字；不查的类型返回 false。扫描、改写和收集句子共用这一个判断。
func piecesFor(rel, src string) ([]piece, bool) {
	switch {
	case strings.HasSuffix(rel, ".go"):
		return goPieces(src), true
	case strings.HasSuffix(rel, ".md"):
		return markdownPieces(src), true
	case strings.HasSuffix(rel, ".sh") || strings.HasSuffix(rel, ".ps1") || shellScript(rel, src):
		return scriptPieces(src), true
	case strings.HasSuffix(rel, ".json"):
		return jsonishPieces(rel, src), true
	}
	return nil, false
}

// shellScript 报告没有扩展名的文件是不是 shell 脚本：首行是 #! 加 sh、bash、ash、dash、ksh 或 zsh，
// 可以经 env，解释器后面可以带参数（如 git 钩子的 #!/bin/sh、OpenWrt 服务脚本的 #!/bin/sh /etc/rc.common）。
func shellScript(rel, src string) bool {
	name := rel[strings.LastIndexByte(rel, '/')+1:]
	if strings.Contains(name, ".") || !strings.HasPrefix(src, "#!") {
		return false
	}
	first, _, _ := strings.Cut(src[2:], "\n")
	fields := strings.Fields(first)
	if len(fields) > 0 && fields[0][strings.LastIndexByte(fields[0], '/')+1:] == "env" {
		fields = fields[1:]
		for len(fields) > 0 && (strings.HasPrefix(fields[0], "-") || strings.Contains(fields[0], "=")) {
			fields = fields[1:]
		}
	}
	if len(fields) == 0 {
		return false
	}
	switch fields[0][strings.LastIndexByte(fields[0], '/')+1:] {
	case "sh", "bash", "ash", "dash", "ksh", "zsh":
		return true
	}
	return false
}

func goPieces(src string) []piece {
	fset := token.NewFileSet()
	file := fset.AddFile("f.go", fset.Base(), len(src))
	var s scanner.Scanner
	s.Init(file, []byte(src), nil, 0)
	var out []piece
	for {
		pos, tok, lit := s.Scan()
		if tok == token.EOF {
			break
		}
		if tok != token.STRING {
			continue
		}
		off := file.Offset(pos)
		decoded, at, ok := decodeGo(lit, off)
		if !ok {
			continue
		}
		out = append(out, piece{text: decoded, at: at, tail: off + len(lit) - 1, kind: "go"})
	}
	return out
}

func decodeGo(lit string, off int) (string, []int, bool) {
	if len(lit) < 2 {
		return "", nil, false
	}
	if lit[0] == '`' {
		body := lit[1 : len(lit)-1]
		var b strings.Builder
		at := make([]int, 0, len(body))
		for i := 0; i < len(body); {
			r, n := utf8.DecodeRuneInString(body[i:])
			b.WriteRune(r)
			at = append(at, off+1+i)
			i += n
		}
		return b.String(), at, true
	}
	value, err := strconv.Unquote(lit)
	if err != nil {
		return "", nil, false
	}
	at := make([]int, 0, utf8.RuneCountInString(value))
	i := 1
	end := len(lit) - 1
	for i < end && len(at) < utf8.RuneCountInString(value) {
		if lit[i] == '\\' {
			at = append(at, off+i)
			if i+1 < end && lit[i+1] == 'u' && i+6 <= end {
				i += 6
			} else if i+1 < end && lit[i+1] == 'U' && i+10 <= end {
				i += 10
			} else if i+1 < end && lit[i+1] == 'x' && i+4 <= end {
				i += 4
			} else if i+1 < end && lit[i+1] >= '0' && lit[i+1] <= '7' {
				i += 2
				for n := 0; n < 2 && i < end && lit[i] >= '0' && lit[i] <= '7'; n++ {
					i++
				}
			} else {
				i += 2
			}
			continue
		}
		_, n := utf8.DecodeRuneInString(lit[i:])
		at = append(at, off+i)
		i += n
	}
	if len(at) != utf8.RuneCountInString(value) {
		return value, nil, false
	}
	return value, at, true
}

func markdownPieces(src string) []piece {
	var out []piece
	fence := false
	var text []rune
	var at []int
	flush := func() {
		if len(text) == 0 {
			return
		}
		tail := 0
		if n := len(at); n > 0 {
			_, size := utf8.DecodeRuneInString(src[at[n-1]:])
			tail = at[n-1] + size
		}
		addPiece(&out, string(text), append([]int(nil), at...), tail, "md")
		text = nil
		at = nil
	}
	i := 0
	for i <= len(src) {
		next := strings.IndexByte(src[i:], '\n')
		end := len(src)
		if next >= 0 {
			end = i + next
		}
		line := src[i:end]
		switch {
		case strings.HasPrefix(line, "```"):
			flush()
			fence = !fence
		case fence:
		case strings.TrimSpace(line) == "":
			flush()
		default:
			if len(text) > 0 && i > 0 {
				text = append(text, '\n')
				at = append(at, i-1)
			}
			appendMaskedLine(&text, &at, src, i, end)
		}
		if next < 0 {
			break
		}
		i = end + 1
	}
	flush()
	return out
}

// appendMaskedLine 把一行放进段落,行内代码换成同样个数的空字节。
func appendMaskedLine(text *[]rune, at *[]int, src string, from, to int) {
	j := from
	for j < to {
		r, n := utf8.DecodeRuneInString(src[j:])
		if r != '`' {
			*text = append(*text, r)
			*at = append(*at, j)
			j += n
			continue
		}
		end := to
		k := j + n
		for k < to {
			rr, nn := utf8.DecodeRuneInString(src[k:])
			if rr == '`' {
				end = k + nn
				break
			}
			k += nn
		}
		for p := j; p < end; {
			_, nn := utf8.DecodeRuneInString(src[p:])
			*text = append(*text, 0)
			*at = append(*at, p)
			p += nn
		}
		j = end
	}
}

func addPiece(out *[]piece, text string, at []int, tail int, kind string) {
	if !hasHan([]rune(text)) || !strings.ContainsAny(text, ",;:?!()，；：？！（）") {
		return
	}
	*out = append(*out, piece{text: text, at: at, tail: tail, kind: kind})
}

func scriptPieces(src string) []piece {
	masked := maskShellSource(src)
	var out []piece
	lineStart := 0
	for lineStart <= len(src) {
		next := strings.IndexByte(src[lineStart:], '\n')
		end := len(src)
		if next >= 0 {
			end = lineStart + next
		}
		line := src[lineStart:end]
		trim := strings.TrimLeft(line, " \t")
		if !strings.HasPrefix(trim, "#") && outputLine(line) {
			scanQuotes(masked, lineStart, end, &out, "script")
		}
		if next < 0 {
			break
		}
		lineStart = end + 1
	}
	kept := out[:0]
	for _, p := range out {
		if strings.HasPrefix(strings.TrimSpace(p.text), "#") {
			continue
		}
		kept = append(kept, p)
	}
	return kept
}

// maskShellSource 把 $(...) 和反引号命令换成空字节。
// 引号里的括号按脚本语法配对,长度不变,下标仍对得上原文件。
func maskShellSource(src string) string {
	b := []byte(src)
	inSingle, inDouble := false, false
	for i := 0; i < len(b); i++ {
		c := b[i]
		if inSingle {
			if c == '\'' {
				inSingle = false
			}
			continue
		}
		if c == '\\' && inDouble && i+1 < len(b) {
			i++
			continue
		}
		if c == '\'' && !inDouble {
			inSingle = true
			continue
		}
		if c == '"' {
			inDouble = !inDouble
			continue
		}
		if c == '$' && i+1 < len(b) && b[i+1] == '(' {
			if end := scanDollarParen(b, i); end > i {
				for k := i; k <= end; k++ {
					b[k] = 0
				}
				i = end
			}
			continue
		}
		if c == '`' {
			if end := scanBacktick(b, i); end > i {
				for k := i; k <= end; k++ {
					b[k] = 0
				}
				i = end
			}
		}
	}
	return string(b)
}

func scanDollarParen(b []byte, i int) int {
	depth := 0
	inSingle, inDouble := false, false
	for j := i + 1; j < len(b); j++ {
		c := b[j]
		if inSingle {
			if c == '\'' {
				inSingle = false
			}
			continue
		}
		if c == '\\' && inDouble && j+1 < len(b) {
			j++
			continue
		}
		if c == '`' && !inDouble {
			if end := scanBacktick(b, j); end > j {
				j = end
			}
			continue
		}
		if c == '\'' && !inDouble {
			inSingle = true
			continue
		}
		if c == '"' {
			inDouble = !inDouble
			continue
		}
		if inDouble {
			continue
		}
		switch c {
		case '(':
			depth++
		case ')':
			depth--
			if depth == 0 {
				return j
			}
		}
	}
	return -1
}

func scanBacktick(b []byte, i int) int {
	for j := i + 1; j < len(b); j++ {
		if b[j] == '\\' && j+1 < len(b) {
			j++
			continue
		}
		if b[j] == '`' {
			return j
		}
	}
	return -1
}

// outputLine 报告这一行是不是把引号里的句子打印给人看：行里有下面哪个输出命令，或包了一层的输出函数
// （安装脚本的 usage_error、tx_fail）。引号只在同一行里配对，有两类读不到：没带引号的段落，如 here-doc 里的
// 用法说明；行里第一个引号收的是上一行开的单引号，如多行 awk 程序的结尾行再接 die，这一行的句子读不到。
func outputLine(line string) bool {
	words := []string{
		"echo", "printf", "die", "say", "fail", "throw",
		"warn", "err", "ok", "bad", "abort", "skip", "step", "logger",
		"usage_error", "tx_fail",
		"Write-Host", "Write-Output", "Write-Error", "Write-Warning",
	}
	for _, w := range words {
		if wordAt(line, w) {
			return true
		}
	}
	return false
}

func wordAt(line, word string) bool {
	i := 0
	for {
		j := strings.Index(line[i:], word)
		if j < 0 {
			return false
		}
		j += i
		before := j == 0 || !isIdent(rune(line[j-1]))
		after := j+len(word) >= len(line) || !isIdent(rune(line[j+len(word)]))
		if before && after {
			return true
		}
		i = j + len(word)
	}
}

func isIdent(r rune) bool {
	return (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9') || r == '_' || r == '-'
}

func jsonishPieces(rel, src string) []piece {
	if strings.HasSuffix(rel, ".json") {
		var out []piece
		scanQuotes(src, 0, len(src), &out, "json")
		return out
	}
	return markdownPieces(src)
}

func scanQuotes(src string, from, to int, out *[]piece, kind string) {
	i := from
	for i < to {
		c := src[i]
		if c != '"' && c != '\'' {
			i++
			continue
		}
		j := i + 1
		for j < to && src[j] != c {
			if c == '"' && src[j] == '\\' && j+1 < to {
				j += 2
				continue
			}
			j++
		}
		if j >= to {
			break
		}
		pushText(out, src, i+1, j, kind)
		i = j + 1
	}
}

func pushText(out *[]piece, src string, from, to int, kind string) {
	if from < 0 || to > len(src) || from >= to {
		return
	}
	text := src[from:to]
	if !hasHan([]rune(text)) || !strings.ContainsAny(text, ",;:?!()，；：？！（）") {
		return
	}
	at := make([]int, 0, utf8.RuneCountInString(text))
	for i := range text {
		if utf8.RuneStart(text[i]) {
			at = append(at, from+i)
		}
	}
	*out = append(*out, piece{text: text, at: at, tail: to, kind: kind})
}

func mixedParenAt(text string) int {
	bad := MixedParens(text)
	if len(bad) == 0 {
		return -1
	}
	return bad[0]
}

func lineOf(src string, index int) int {
	return 1 + strings.Count(src[:index], "\n")
}

func trim(s string) string {
	s = strings.TrimSpace(s)
	if len([]rune(s)) > 80 {
		return string([]rune(s)[:80])
	}
	return s
}

// skipDir 说遍历到的目录要不要跳过。
// 扫描的根目录本身不跳过：检出目录叫什么都照常扫，工作树也可能叫 web。
// web 是前端，归界面的检查器管，只跳过根下一层的；别处叫 web 的目录照常扫。
// 其余几项是版本库、链接工作树、构建缓存和第三方代码，在任何一层按整名跳过。
func skipDir(root, path string, d os.DirEntry) bool {
	if d == nil || !d.IsDir() {
		return false
	}
	rel, err := filepath.Rel(root, path)
	if err != nil || rel == "." {
		return false
	}
	switch d.Name() {
	case ".git", "node_modules", "vendor", ".build-cache", ".worktrees":
		return true
	case "web":
		return rel == "web"
	default:
		return false
	}
}

func skipFile(rel string) bool {
	if rel == "docs/guide.md" {
		return true
	}
	if strings.HasPrefix(rel, "kernel/") && !strings.HasSuffix(rel, ".md") {
		return true
	}
	if strings.HasPrefix(rel, "internal/punct/") {
		return true
	}
	if strings.HasSuffix(rel, "_test.go") {
		return true
	}
	if strings.Contains(rel, "/generated/") {
		return true
	}
	return false
}
