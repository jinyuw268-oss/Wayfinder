// Package punct 判断写给人看的中文里,哪些半角标点要换成全角。
// 规则与界面用的是同一套:逗号、分号、冒号、问号、叹号、括号用全角,两边不留空格。
// 网址、地址、时刻、主机加端口、命令、代码和要照着输入的写法不动。
package punct

import (
	"strings"
	"unicode/utf8"
)

const hanMin, hanMax = '\u4e00', '\u9fff'

// Hit 是一句里该换成全角的一段。Index、End 按 Unicode 码位计,不含代理对。
type Hit struct {
	Index  int
	End    int
	Insert string
}

// Hits 返回该换成全角的位置。没有汉字的句子不查。
func Hits(text string) []Hit {
	rs := []rune(text)
	if !hasHan(rs) {
		return nil
	}
	mask := maskRunes(rs)
	var hits []Hit
	var opens []opener
	for i := 0; i < len(rs); i++ {
		if mask[i] {
			continue
		}
		c := rs[i]
		if c == '(' || c == '（' {
			if c == '(' && (lookaround(rs, i) || (i > 0 && rs[i-1] == ']') || callAt(rs, mask, i)) {
				if end := matchClose(rs, i); end > i {
					if rs[end] == '）' {
						hits = append(hits, Hit{end, end + 1, ")"})
					}
					i = end
				}
				continue
			}
			if c == '(' && (spacedBoth(rs, i) || prevNonSpace(rs, i) == '.') {
				continue
			}
			opens = append(opens, opener{i, c == '（'})
			continue
		}
		if c == ')' || c == '）' {
			var open opener
			ok := false
			if len(opens) > 0 {
				open = opens[len(opens)-1]
				opens = opens[:len(opens)-1]
				ok = true
			}
			if c == ')' && spacedBoth(rs, i) {
				continue
			}
			if !ok {
				if c == ')' && (hasHanRune(nextNonSpace(rs, i)) || hasHanRune(prevNonSpace(rs, i))) {
					a, b := eat(rs, i)
					hits = append(hits, Hit{a, b, "）"})
				}
				continue
			}
			if !open.full && c == ')' && !parenBesideHan(rs, open.at, i) {
				continue
			}
			if !open.full {
				a, b := eat(rs, open.at)
				hits = append(hits, Hit{a, b, "（"})
			}
			if c == ')' {
				a, b := eat(rs, i)
				hits = append(hits, Hit{a, b, "）"})
			}
			continue
		}
		insert, known := half[c]
		if !known || spacedBoth(rs, i) {
			continue
		}
		left := prevNonSpace(rs, i)
		right := nextNonSpace(rs, i)
		switch c {
		case ',':
			if isDigit(left) && isDigit(right) {
				continue
			}
			leftToken := trailingClass(rs[:i], isHexDot)
			rightToken := leadingClass(trimLeftSpace(rs[i+1:]), isHexDot)
			if hasDigit(leftToken) && hasDigit(rightToken) {
				continue
			}
			if !hasHanRune(left) && !hasHanRune(right) && !hasHanBack(rs, i, 24) {
				continue
			}
		case ':':
			if schemeAfterHole(rs, i) || addressPort(rs, i) {
				continue
			}
			clause := prevClause(rs, i)
			if clause == '「' || (isASCIILetter(clause) && !colonAfterWord(rs, i)) {
				continue
			}
			if !hasHanRune(clause) && !hasHanRune(right) && right != '「' && !isCloser(clause) {
				continue
			}
		case ';':
			if !hasHanBack(rs, i, 24) && !hasHanRune(left) && !hasHanRune(right) {
				continue
			}
		case '?', '!':
			if !hasHanRune(left) || (c == '!' && i+1 < len(rs) && rs[i+1] == '=') {
				continue
			}
		default:
			continue
		}
		a, b := eat(rs, i)
		hits = append(hits, Hit{a, b, insert})
	}
	for _, open := range opens {
		if open.full || !parenBesideHan(rs, open.at, len(rs)) {
			continue
		}
		a, b := eat(rs, open.at)
		hits = append(hits, Hit{a, b, "（"})
	}
	const full = "，；：？！（）"
	for i, c := range rs {
		if !containsRune(full, c) || mask[i] {
			continue
		}
		prev, next := runeAt(rs, i-1), runeAt(rs, i+1)
		if prev != ' ' && prev != '\n' && next != ' ' {
			continue
		}
		a, b := eat(rs, i)
		hits = append(hits, Hit{a, b, string(c)})
	}
	return dedupe(hits)
}

// Apply 把 Hits 指出的位置换成全角,并去掉紧贴着的空格。
func Apply(text string) string {
	hits := Hits(text)
	if len(hits) == 0 {
		return text
	}
	rs := []rune(text)
	for i := len(hits) - 1; i >= 0; i-- {
		h := hits[i]
		ins := []rune(h.Insert)
		rs = append(rs[:h.Index], append(ins, rs[h.End:]...)...)
	}
	return string(rs)
}

var half = map[rune]string{',': "，", ';': "；", ':': "：", '?': "？", '!': "！"}

func dedupe(hits []Hit) []Hit {
	for i := 1; i < len(hits); i++ {
		for j := i; j > 0 && (hits[j].Index < hits[j-1].Index || (hits[j].Index == hits[j-1].Index && hits[j].End < hits[j-1].End)); j-- {
			hits[j], hits[j-1] = hits[j-1], hits[j]
		}
	}
	out := hits[:0]
	covered := -1
	for _, h := range hits {
		if h.Index < covered {
			continue
		}
		out = append(out, h)
		covered = h.End
	}
	return out
}

func eat(rs []rune, i int) (int, int) {
	index, end := i, i+1
	for index > 0 && (rs[index-1] == ' ' || rs[index-1] == '\t') {
		index--
	}
	if index > 0 && (rs[index-1] == '\n' || rs[index-1] == '\r') {
		prev := runeAt(rs, index-2)
		if prev != '\n' && prev != '\r' {
			index--
		}
	}
	for end < len(rs) && (rs[end] == ' ' || rs[end] == '\t') {
		end++
	}
	return index, end
}

func spacedBoth(rs []rune, i int) bool {
	return runeAt(rs, i-1) == ' ' && runeAt(rs, i+1) == ' '
}

func prevNonSpace(rs []rune, i int) rune {
	return prevVisible(rs, i, false)
}

func prevClause(rs []rune, i int) rune {
	return prevVisible(rs, i, true)
}

// prevVisible 往回找一个看得见的字。空字节、行内代码和 Markdown 链接当成没有字。
func prevVisible(rs []rune, i int, skipNL bool) rune {
	k := i - 1
	for k >= 0 {
		c := rs[k]
		if c == ' ' || c == '\t' || c == 0 || (skipNL && (c == '\n' || c == '\r')) {
			k--
			continue
		}
		if c == '`' {
			p := k - 1
			for p >= 0 && rs[p] != '`' && rs[p] != '\n' && rs[p] != '\r' {
				p--
			}
			if p >= 0 && rs[p] == '`' {
				k = p - 1
				continue
			}
		}
		if c == ')' || c == '）' {
			if br := linkStart(rs, k); br >= 0 {
				k = br - 1
				continue
			}
		}
		return c
	}
	return 0
}

// hasHanBack 往回看 n 个看得见的字里有没有汉字。链接和行内代码不计入这 n 个。
func hasHanBack(rs []rune, i, n int) bool {
	k := i - 1
	seen := 0
	for k >= 0 && seen < n {
		c := rs[k]
		if c == ' ' || c == '\t' || c == 0 {
			k--
			continue
		}
		if c == '`' {
			p := k - 1
			for p >= 0 && rs[p] != '`' && rs[p] != '\n' && rs[p] != '\r' {
				p--
			}
			if p >= 0 && rs[p] == '`' {
				k = p - 1
				continue
			}
		}
		if c == ')' || c == '）' {
			if br := linkStart(rs, k); br >= 0 {
				k = br - 1
				continue
			}
		}
		if hasHanRune(c) {
			return true
		}
		seen++
		k--
	}
	return false
}

func nextNonSpace(rs []rune, i int) rune {
	for k := i + 1; k < len(rs); k++ {
		c := rs[k]
		if c != ' ' && c != '\t' && c != 0 {
			return c
		}
	}
	return 0
}

func maskRunes(rs []rune) []bool {
	mask := make([]bool, len(rs))
	mark := func(a, b int) {
		if a < 0 {
			a = 0
		}
		if b > len(rs) {
			b = len(rs)
		}
		for i := a; i < b; i++ {
			mask[i] = true
		}
	}
	for i := 0; i < len(rs); i++ {
		if end := scanURL(rs, i); end > i {
			mark(i, end)
		}
		if end := scanIPv4(rs, i); end > i {
			mark(i, end)
		}
		if end := scanIPv6(rs, i); end > i {
			mark(i, end)
		}
		if end := scanMAC(rs, i); end > i {
			mark(i, end)
		}
		if end := scanClock(rs, i); end > i {
			mark(i, end)
		}
		if end := scanHostPort(rs, i); end > i {
			mark(i, end)
		}
		if end := scanDoubleColon(rs, i); end > i {
			mark(i, end)
		}
		if rs[i] == '`' {
			j := i + 1
			for j < len(rs) && rs[j] != '`' {
				j++
			}
			if j < len(rs) {
				mark(i, j+1)
			}
		}
	}
	return mask
}

func scanURL(rs []rune, i int) int {
	if !isASCIILetter(rs[i]) {
		return -1
	}
	j := i + 1
	for j < len(rs) && isScheme(rs[j]) {
		j++
	}
	if j+2 >= len(rs) || rs[j] != ':' || rs[j+1] != '/' || rs[j+2] != '/' {
		return -1
	}
	j += 3
	for j < len(rs) && !isSpace(rs[j]) && rs[j] != ')' && rs[j] != '）' {
		j++
	}
	return j
}

func scanIPv4(rs []rune, i int) int {
	if !boundary(rs, i) {
		return -1
	}
	end, ok := dotted(rs, i, 4)
	if !ok {
		return -1
	}
	if end < len(rs) && rs[end] == ':' {
		if e, ok := digits(rs, end+1, 1); ok && boundary(rs, e) {
			return e
		}
	}
	if boundary(rs, end) {
		return end
	}
	return -1
}

func scanIPv6(rs []rune, i int) int {
	if !boundary(rs, i) {
		return -1
	}
	j := i
	groups := 0
	for groups < 7 {
		e, ok := hexes(rs, j, 1, 4)
		if !ok || e >= len(rs) || rs[e] != ':' {
			break
		}
		groups++
		j = e + 1
	}
	if groups < 2 {
		return -1
	}
	for j < len(rs) && (isHex(rs[j]) || rs[j] == ':') {
		j++
	}
	if j < len(rs) && rs[j] == '/' {
		if e, ok := digits(rs, j+1, 1); ok && e-j-1 <= 3 {
			j = e
		}
	}
	if !boundary(rs, j) {
		return -1
	}
	return j
}

func scanMAC(rs []rune, i int) int {
	if !boundary(rs, i) {
		return -1
	}
	j := i
	for n := 0; n < 6; n++ {
		e, ok := hexes(rs, j, 2, 2)
		if !ok {
			return -1
		}
		j = e
		if n < 5 {
			if j >= len(rs) || rs[j] != ':' {
				return -1
			}
			j++
		}
	}
	if !boundary(rs, j) {
		return -1
	}
	return j
}

func scanClock(rs []rune, i int) int {
	if !boundary(rs, i) {
		return -1
	}
	e, ok := digits(rs, i, 1)
	if !ok || e-i > 2 || e >= len(rs) || rs[e] != ':' {
		return -1
	}
	m, ok := digits(rs, e+1, 2)
	if !ok || m-(e+1) != 2 {
		return -1
	}
	if m < len(rs) && rs[m] == ':' {
		s, ok := digits(rs, m+1, 2)
		if ok && s-(m+1) == 2 && boundary(rs, s) {
			return s
		}
	}
	if boundary(rs, m) {
		return m
	}
	return -1
}

func scanHostPort(rs []rune, i int) int {
	if !boundary(rs, i) || !isHost(rs[i]) {
		return -1
	}
	j := i + 1
	for j < len(rs) && isHost(rs[j]) {
		j++
	}
	if j >= len(rs) || rs[j] != ':' {
		return -1
	}
	e, ok := digits(rs, j+1, 1)
	if !ok || !boundary(rs, e) {
		return -1
	}
	return e
}

func scanDoubleColon(rs []rune, i int) int {
	if i+1 >= len(rs) || rs[i] != ':' || rs[i+1] != ':' {
		return -1
	}
	if i > 0 {
		p := rs[i-1]
		if isASCIILetter(p) || isDigit(p) || p == ':' {
			return -1
		}
	}
	j := i + 2
	for j < len(rs) && (isHex(rs[j]) || rs[j] == ':') {
		j++
	}
	return j
}

func dotted(rs []rune, i, groups int) (int, bool) {
	j := i
	for g := 0; g < groups; g++ {
		e, ok := digits(rs, j, 1)
		if !ok || e-j > 3 {
			return 0, false
		}
		j = e
		if g+1 < groups {
			if j >= len(rs) || rs[j] != '.' {
				return 0, false
			}
			j++
		}
	}
	return j, true
}

func digits(rs []rune, i, min int) (int, bool) {
	j := i
	for j < len(rs) && isDigit(rs[j]) {
		j++
	}
	return j, j-i >= min
}

func hexes(rs []rune, i, min, max int) (int, bool) {
	j := i
	for j < len(rs) && j-i < max && isHex(rs[j]) {
		j++
	}
	return j, j-i >= min
}

func boundary(rs []rune, i int) bool {
	left, right := false, false
	if i > 0 {
		left = isWord(rs[i-1])
	}
	if i < len(rs) {
		right = isWord(rs[i])
	}
	return left != right
}

func identCall(inner []rune) bool {
	if len(inner) == 0 || !(isASCIILetter(inner[0]) || inner[0] == '_') {
		return false
	}
	has := false
	for _, r := range inner {
		if isWord(r) || r == '.' {
			if isWord(r) {
				has = true
			}
			continue
		}
		return false
	}
	return has
}

func trailingClass(rs []rune, ok func(rune) bool) []rune {
	i := len(rs)
	for i > 0 && ok(rs[i-1]) {
		i--
	}
	return rs[i:]
}

func leadingClass(rs []rune, ok func(rune) bool) []rune {
	i := 0
	for i < len(rs) && ok(rs[i]) {
		i++
	}
	return rs[:i]
}

func trimLeftSpace(rs []rune) []rune {
	i := 0
	for i < len(rs) && (rs[i] == ' ' || rs[i] == '\t') {
		i++
	}
	return rs[i:]
}

func sliceBack(rs []rune, i, n int) []rune {
	a := i - n
	if a < 0 {
		a = 0
	}
	return rs[a:i]
}

// stripNUL 去掉命令替换留下的空字节。必须另起一片,写回原数组会把后面的标点挪到命令替换的位置上。
func stripNUL(rs []rune) []rune {
	out := make([]rune, 0, len(rs))
	for _, r := range rs {
		if r != 0 {
			out = append(out, r)
		}
	}
	return out
}

func hasHan(rs []rune) bool {
	for _, r := range rs {
		if r >= hanMin && r <= hanMax {
			return true
		}
	}
	return false
}

func hasHanRune(r rune) bool { return r >= hanMin && r <= hanMax }

// parenBesideHan 报告这对半角括号要不要当成挨着汉字的句子标点。
// 左括号前面、右括号后面（跳过空白）或者括号里面有汉字，才换成全角。
// 英文日志里的 (0.01s) 两边和里面都没有汉字，保持半角。
func parenBesideHan(rs []rune, open, close int) bool {
	if hasHanRune(prevNonSpace(rs, open)) {
		return true
	}
	if close >= 0 && close < len(rs) && hasHanRune(nextNonSpace(rs, close)) {
		return true
	}
	end := close
	if end > len(rs) {
		end = len(rs)
	}
	for k := open + 1; k < end; k++ {
		if hasHanRune(rs[k]) {
			return true
		}
	}
	return false
}

func hasDigit(rs []rune) bool {
	for _, r := range rs {
		if isDigit(r) {
			return true
		}
	}
	return false
}

func isDigit(r rune) bool       { return r >= '0' && r <= '9' }
func isASCIILetter(r rune) bool { return (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') }
func isWord(r rune) bool        { return isASCIILetter(r) || isDigit(r) || r == '_' }
func isHex(r rune) bool {
	return isDigit(r) || (r >= 'a' && r <= 'f') || (r >= 'A' && r <= 'F')
}
func isHexDot(r rune) bool { return isHex(r) || r == ':' || r == '.' }
func isHost(r rune) bool   { return isASCIILetter(r) || isDigit(r) || r == '.' || r == '-' }
func isScheme(r rune) bool {
	return isASCIILetter(r) || isDigit(r) || r == '+' || r == '.' || r == '-'
}
func isSpace(r rune) bool {
	return r == ' ' || r == '\t' || r == '\n' || r == '\r' || r == '\v' || r == '\f'
}
func isCloser(r rune) bool {
	return r == '）' || r == '」'
}

type opener struct {
	at   int
	full bool
}

func lookaround(rs []rune, i int) bool {
	rest := string(rs[i+1:])
	return strings.HasPrefix(rest, "?=") || strings.HasPrefix(rest, "?!") ||
		strings.HasPrefix(rest, "?<=") || strings.HasPrefix(rest, "?<!")
}

func callAt(rs []rune, mask []bool, i int) bool {
	depth := 1
	j := i + 1
	for ; j < len(rs) && depth > 0; j++ {
		if mask[j] {
			continue
		}
		if rs[j] == '(' {
			depth++
		} else if rs[j] == ')' || rs[j] == '）' {
			depth--
		}
	}
	inner := rs[i+1:]
	if depth == 0 {
		inner = rs[i+1 : j-1]
	}
	return depth == 0 && identCall(stripNUL(inner)) && isWord(prevNonSpace(rs, i))
}

func matchClose(rs []rune, open int) int {
	depth := 1
	for j := open + 1; j < len(rs); j++ {
		switch rs[j] {
		case '(', '（':
			depth++
		case ')', '）':
			depth--
			if depth == 0 {
				return j
			}
		}
	}
	return -1
}

// linkStart 若 close 是 Markdown 链接的右括号,返回左方括号的位置。
func linkStart(rs []rune, close int) int {
	depth := 1
	open := -1
	for j := close - 1; j >= 0; j-- {
		switch rs[j] {
		case ')', '）':
			depth++
		case '(', '（':
			depth--
			if depth == 0 {
				open = j
				j = -1
			}
		}
	}
	if open <= 0 || rs[open-1] != ']' {
		return -1
	}
	depth = 1
	for j := open - 2; j >= 0; j-- {
		switch rs[j] {
		case ']':
			depth++
		case '[':
			depth--
			if depth == 0 {
				return j
			}
		}
	}
	return -1
}

func schemeAfterHole(rs []rune, i int) bool {
	if i+2 >= len(rs) || rs[i+1] != '/' || rs[i+2] != '/' {
		return false
	}
	if i > 0 && rs[i-1] == 0 {
		return true
	}
	return formatVerbEnd(rs, i)
}

func addressPort(rs []rune, i int) bool {
	return i >= 2 && rs[i-2] == '地' && rs[i-1] == '址' && strings.HasPrefix(string(rs[i+1:]), "端口")
}

// colonAfterWord 说英文字母后面的冒号是不是句子里的冒号,格式动词(%s:)也按这条。
// 后面紧跟汉字或「才算;隔着空格或命令替换的(apigen: …、$kver:$(…))是命令行和报错前缀的写法。
// 紧跟「端口」的是要照着输入的 IP:端口;前面是 %s:%d 的是「路径:行号:」位置写法,
// 编译器、grep 和编辑器都认它,这两种也留半角。
func colonAfterWord(rs []rune, i int) bool {
	next := runeAt(rs, i+1)
	if !hasHanRune(next) && next != '「' {
		return false
	}
	return !strings.HasPrefix(string(rs[i+1:]), "端口") && !strings.HasSuffix(string(rs[:i]), "%s:%d")
}

func formatVerbEnd(rs []rune, i int) bool {
	if i == 0 || !isASCIILetter(rs[i-1]) {
		return false
	}
	j := i - 2
	if j >= 0 && rs[j] == '.' {
		j--
		for j >= 0 && isDigit(rs[j]) {
			j--
		}
	}
	for j >= 0 && isDigit(rs[j]) {
		j--
	}
	for j >= 0 && strings.ContainsRune("-+#0 ", rs[j]) {
		j--
	}
	if j >= 0 && rs[j] == ']' {
		j--
		for j >= 0 && isDigit(rs[j]) {
			j--
		}
		if j < 0 || rs[j] != '[' {
			return false
		}
		j--
	}
	return j >= 0 && rs[j] == '%'
}

// MixedParens 返回一对里开括号和闭括号宽度不同的位置。
// 行内代码和格式占位符当成没有字。
func MixedParens(text string) []int {
	rs := []rune(text)
	type item struct {
		at   int
		full bool
	}
	var st []item
	var bad []int
	for i := 0; i < len(rs); {
		if rs[i] == 0 {
			i++
			continue
		}
		if rs[i] == '`' {
			j := i + 1
			for j < len(rs) && rs[j] != '`' && rs[j] != '\n' {
				j++
			}
			if j < len(rs) && rs[j] == '`' {
				i = j + 1
				continue
			}
		}
		if n := formatVerbLen(rs, i); n > 0 {
			i += n
			continue
		}
		switch rs[i] {
		case '(', '（':
			st = append(st, item{i, rs[i] == '（'})
		case ')', '）':
			if len(st) == 0 {
				break
			}
			open := st[len(st)-1]
			st = st[:len(st)-1]
			if open.full != (rs[i] == '）') {
				bad = append(bad, open.at, i)
			}
		}
		i++
	}
	return bad
}

func formatVerbLen(rs []rune, i int) int {
	if i >= len(rs) || rs[i] != '%' {
		return 0
	}
	if i+1 < len(rs) && rs[i+1] == '%' {
		return 2
	}
	j := i + 1
	if j < len(rs) && rs[j] == '[' {
		j++
		for j < len(rs) && isDigit(rs[j]) {
			j++
		}
		if j >= len(rs) || rs[j] != ']' {
			return 0
		}
		j++
	}
	for j < len(rs) && strings.ContainsRune("-+#0 ", rs[j]) {
		j++
	}
	for j < len(rs) && isDigit(rs[j]) {
		j++
	}
	if j < len(rs) && rs[j] == '.' {
		j++
		for j < len(rs) && isDigit(rs[j]) {
			j++
		}
	}
	if j < len(rs) && isASCIILetter(rs[j]) {
		return j - i + 1
	}
	return 0
}

func containsRune(s string, r rune) bool {
	for _, c := range s {
		if c == r {
			return true
		}
	}
	return false
}

func runeAt(rs []rune, i int) rune {
	if i < 0 || i >= len(rs) {
		return 0
	}
	return rs[i]
}

// ByteIndex 把码位下标换成 UTF-8 字节下标。
func ByteIndex(s string, runeIndex int) int {
	if runeIndex <= 0 {
		return 0
	}
	n := 0
	for i := range s {
		if n == runeIndex {
			return i
		}
		n++
	}
	if n == runeIndex {
		return len(s)
	}
	return len(s)
}

// RuneLen 返回字符串的码位数。
func RuneLen(s string) int { return utf8.RuneCountInString(s) }
