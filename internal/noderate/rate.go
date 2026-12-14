package noderate

import (
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"

	"wayfinder/internal/model"
	"wayfinder/internal/settings"
)

// maxRecognizedRate 能标明的倍率上限。超过的候选丢掉。
const maxRecognizedRate = 100

// Rate 从显示名识别出的倍率。Marked 为 false 时 Value 无意义。
type Rate struct {
	Marked bool
	Value  float64
}

// RecognizeRate 从节点显示名识别倍率。只看名字,不写设置。
// 规则见文档:成对括号、带边界的倍率写法;开头的纯整数括号当作序号;
// 候选须大于 0 且不超过 100;候选不一致则未标明。
func RecognizeRate(name string) Rate {
	values := collectRates(name)
	if len(values) == 0 {
		return Rate{}
	}
	v := values[0]
	for _, x := range values[1:] {
		if x != v {
			return Rate{}
		}
	}
	return Rate{Marked: true, Value: v}
}

// RateForSubscription 按订阅开关把显示名换成接口上的倍率。
// 内联(手动)订阅忽略开关;远程订阅关掉识别时一律未标明。
func RateForSubscription(sub model.Subscription, name string) *model.NodeRate {
	recognize := sub.Source == model.SourceInline || sub.RecognizeRate
	if !recognize {
		return &model.NodeRate{Status: model.RateUnmarked}
	}
	got := RecognizeRate(name)
	if !got.Marked {
		return &model.NodeRate{Status: model.RateUnmarked}
	}
	return &model.NodeRate{Status: model.RateMarked, Value: got.Value}
}

// RateForNode 用节点所属订阅决定是否识别。找不到订阅时按手动节点识别。
func RateForNode(doc *settings.Document, n model.Node) *model.NodeRate {
	sub := model.Subscription{Source: model.SourceInline}
	if doc != nil {
		for _, s := range doc.Subscriptions {
			if s.ID == n.SubscriptionID {
				sub = s
				break
			}
		}
	}
	return RateForSubscription(sub, n.Name)
}

func collectRates(name string) []float64 {
	covered := make([]bool, len(name))
	var values []float64
	for i := 0; i < len(name); {
		r, size := utf8.DecodeRuneInString(name[i:])
		closer, ok := bracketClosers[r]
		if !ok {
			i += size
			continue
		}
		rest := name[i+size:]
		rel := strings.IndexRune(rest, closer)
		if rel < 0 {
			i += size
			continue
		}
		inner := rest[:rel]
		end := i + size + rel + utf8.RuneLen(closer)
		for k := i; k < end && k < len(covered); k++ {
			covered[k] = true
		}
		if v, ok := bracketValue(name, i, inner); ok {
			values = append(values, v)
		}
		i = end
	}
	values = append(values, keywordRates(name, covered)...)
	return values
}

var bracketClosers = map[rune]rune{
	'[': ']',
	'【': '】',
	'(': ')',
	'（': '）',
}

func bracketValue(name string, start int, inner string) (float64, bool) {
	s := strings.TrimSpace(inner)
	if s == "" {
		return 0, false
	}
	body := s
	suf := false
	last, w := utf8.DecodeLastRuneInString(s)
	if last == 'x' || last == 'X' || last == '×' || last == '倍' {
		suf = true
		body = strings.TrimSpace(s[:len(s)-w])
	}
	if !plainNumber(body) {
		return 0, false
	}
	if !suf && !strings.Contains(body, ".") && leadingOrdinal(name, start) {
		return 0, false
	}
	return acceptNumber(body)
}

func keywordRates(name string, covered []bool) []float64 {
	var values []float64
	for i := 0; i < len(name); {
		if covered[i] || !boundaryBefore(name, i) {
			_, size := utf8.DecodeRuneInString(name[i:])
			i += size
			continue
		}
		if v, end, ok := matchKeyword(name, i); ok {
			for k := i; k < end && k < len(covered); k++ {
				covered[k] = true
			}
			values = append(values, v)
			i = end
			continue
		}
		_, size := utf8.DecodeRuneInString(name[i:])
		i += size
	}
	return values
}

func matchKeyword(name string, i int) (float64, int, bool) {
	if strings.HasPrefix(name[i:], "倍率") {
		j := i + len("倍率")
		j = skipRateSep(name, j)
		token, end, ok := readNumber(name, j)
		if ok && boundaryAfter(name, end) {
			if v, good := acceptNumber(token); good {
				return v, end, true
			}
		}
	}
	r, w := utf8.DecodeRuneInString(name[i:])
	if r == 'x' || r == 'X' || r == '×' {
		token, end, ok := readNumber(name, i+w)
		if ok && boundaryAfter(name, end) {
			if v, good := acceptNumber(token); good && v != 86 && v != 64 {
				return v, end, true
			}
		}
	}
	token, end, ok := readNumber(name, i)
	if !ok {
		return 0, 0, false
	}
	if end >= len(name) {
		return 0, 0, false
	}
	suf, sw := utf8.DecodeRuneInString(name[end:])
	if (suf == 'x' || suf == 'X' || suf == '×' || suf == '倍') && boundaryAfter(name, end+sw) {
		if v, good := acceptNumber(token); good {
			return v, end + sw, true
		}
	}
	return 0, 0, false
}

func skipRateSep(name string, i int) int {
	for i < len(name) {
		r, w := utf8.DecodeRuneInString(name[i:])
		if unicode.IsSpace(r) || r == ':' || r == '：' {
			i += w
			continue
		}
		break
	}
	return i
}

func readNumber(name string, i int) (string, int, bool) {
	if i >= len(name) || name[i] < '0' || name[i] > '9' {
		return "", 0, false
	}
	j := i
	for j < len(name) && name[j] >= '0' && name[j] <= '9' {
		j++
	}
	if j < len(name) && name[j] == '.' {
		k := j + 1
		if k >= len(name) || name[k] < '0' || name[k] > '9' {
			return "", 0, false
		}
		for k < len(name) && name[k] >= '0' && name[k] <= '9' {
			k++
		}
		j = k
	}
	token := name[i:j]
	if !plainNumber(token) {
		return "", 0, false
	}
	return token, j, true
}

func plainNumber(s string) bool {
	if s == "" {
		return false
	}
	i := 0
	if s[0] == '0' {
		i = 1
		if i < len(s) && s[i] != '.' {
			return false
		}
	} else if s[0] >= '1' && s[0] <= '9' {
		for i < len(s) && s[i] >= '0' && s[i] <= '9' {
			i++
		}
	} else {
		return false
	}
	if i == len(s) {
		return true
	}
	if s[i] != '.' {
		return false
	}
	i++
	if i == len(s) {
		return false
	}
	for ; i < len(s); i++ {
		if s[i] < '0' || s[i] > '9' {
			return false
		}
	}
	return true
}

func acceptNumber(token string) (float64, bool) {
	v, err := strconv.ParseFloat(token, 64)
	if err != nil || v <= 0 || v > maxRecognizedRate {
		return 0, false
	}
	return v, true
}

// leadingOrdinal 括号前没有任何字母、数字或汉字时,这个纯整数括号算名称最开头的序号。
// 空白、标点、符号和表情符号都算在序号前面。
func leadingOrdinal(name string, i int) bool {
	for _, r := range name[:i] {
		if unicode.IsLetter(r) || unicode.IsNumber(r) {
			return false
		}
	}
	return true
}

func boundaryBefore(name string, i int) bool {
	if i <= 0 {
		return true
	}
	r, _ := utf8.DecodeLastRuneInString(name[:i])
	return !isToken(r)
}

func boundaryAfter(name string, i int) bool {
	if i >= len(name) {
		return true
	}
	r, _ := utf8.DecodeRuneInString(name[i:])
	return !isToken(r)
}

func isToken(r rune) bool {
	return (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9') || r == '_'
}

// CheckRateCap 校验已经给出的倍率上限。0 与负数、超过 100 都不接受。
func CheckRateCap(v float64, where string) error {
	if v <= 0 || v > maxRecognizedRate {
		return model.NewError(model.CodeBadRequest, where+"倍率上限须大于 0 且不超过 100")
	}
	return nil
}
