package main

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"regexp"
	"slices"
	"strings"
)

// 来源措辞词表:描述代码来历方式的中英文词,以及不应出现在公开仓库里的本机私有路径。
// 刻意用 Unicode 转义与拼接写出,本文件自身也能通过检查;命中时报告取自被查文本本身。
var wordingRE = regexp.MustCompile("(?i)(" + strings.Join([]string{
	"\u53cd\u7f16\u8bd1",                 // 中文词一
	"\u9006\u5411",                       // 中文词二
	"\u89e3\u6790",                       // 中文词三
	"\u5ba1\u8ba1",                       // 中文词四
	"\u8fd8\u539f",                       // 中文词五
	"de" + "compil[a-z]*",                // 英文词一
	"dis" + "assembl[a-z]*",              // 英文词二
	"reverse[\\s_-]*" + "engineer[a-z]*", // 英文词组
	"gh" + "idra",                        // 分析工具名
	"ZCode" + "Data",                     // 本机私有路径
}, "|") + ")")

// findWording 返回命中的原文片段;没有命中返回空串。
func findWording(s string) string {
	return wordingRE.FindString(s)
}

// retiredNames 旧名清单:旧产品名、旧仓库名的缩写、私有工作区名,文件内容、文件路径与提交信息里都不得出现。
// 原词不写进仓库,每项只记名字「连写形式」的字节数与 SHA-256(十六进制):连写形式是把名字按 nameWords 切成词、
// 转成小写后不加分隔符连起来(例如 Foo-Bar_baz 的连写形式是 foobarbaz)。加一项:
// printf '%s' '<连写形式>' | sha256sum 得到摘要,字节数即连写形式的长度。
var retiredNames = []nameDigest{
	{7, "63e8915b1106207c9bdd691afb522bca37c6fc54a6b29b97b5d623f89fe0d082"},  // 旧产品名
	{7, "f501577bf98851b006f8dd72e8c0fb0e9dac9013afbcd74b757345342229491a"},  // 旧仓库名的缩写
	{12, "43a450c100cb894c2af8a17feccf4d9230bb6f9b61d1bc5b46bdeefa887a9bc5"}, // 私有工作区名
}

var retiredSet = newNameSet(retiredNames)

// findRetiredName 返回文本里第一处旧名的原文片段;没有命中返回空串。
func findRetiredName(s string) string {
	return retiredSet.find(s)
}

// nameDigest 一个名字的连写形式的字节数与 SHA-256(十六进制)。
type nameDigest struct {
	n   int
	sum string
}

// nameSet 名字清单的摘要与其中出现的字节数(升序)。
type nameSet struct {
	lens []int
	sums map[[sha256.Size]byte]bool
}

func newNameSet(list []nameDigest) nameSet {
	set := nameSet{sums: map[[sha256.Size]byte]bool{}}
	for i, d := range list {
		b, err := hex.DecodeString(d.sum)
		if err != nil || len(b) != sha256.Size || d.n <= 0 {
			panic(fmt.Sprintf("repocheck: 旧名清单第 %d 项应为「字节数, SHA-256」", i+1))
		}
		set.sums[[sha256.Size]byte(b)] = true
		if !slices.Contains(set.lens, d.n) {
			set.lens = append(set.lens, d.n)
		}
	}
	slices.Sort(set.lens)
	return set
}

// find 返回 s 里第一处清单中名字的原文片段;没有命中返回空串。按 nameWords 切词并转小写,从每个词起把它和后面
// 至多两个词连起来,取开头 n 个字节算 SHA-256 与清单比对(n 取清单里出现的各个字节数)。所以连写、带连字符、
// 带下划线、空格隔开、驼峰与全大写的写法,拆成至多 3 段再拼接的字符串,以及以名字开头的复合词都能拦住;
// 名字从别的词中间开始时不算,免得误报。
func (set nameSet) find(s string) string {
	if len(set.lens) == 0 {
		return ""
	}
	limit := set.lens[len(set.lens)-1]
	words := nameWords(s)
	buf := make([]byte, 0, 2*limit)
	var ends [3]int // ends[j]:连上第 i+j 个词后 buf 的长度
	for i := range words {
		buf = buf[:0]
		for k := i; k < len(words) && k < i+3 && len(buf) < limit; k++ {
			for j := words[k][0]; j < words[k][1]; j++ {
				buf = append(buf, lowerASCII(s[j]))
			}
			ends[k-i] = len(buf)
		}
		for _, n := range set.lens {
			if len(buf) < n {
				break
			}
			if set.sums[sha256.Sum256(buf[:n])] {
				k := i
				for ends[k-i] < n {
					k++
				}
				return s[words[i][0]:words[k][1]]
			}
		}
	}
	return ""
}

// nameWords 把 s 切成词,返回每个词在 s 里的起止字节位置。连续的 ASCII 字母与数字算一段,其余字符都是分隔;
// 段里在小写字母或数字后接大写字母处、连续大写字母后接「大写 + 小写」处(如 HTTPServer 切成 HTTP 与 Server)再切开。
func nameWords(s string) [][2]int {
	var words [][2]int
	start := -1
	for i := 0; i < len(s); i++ {
		c := s[i]
		if !isAlnumASCII(c) {
			if start >= 0 {
				words = append(words, [2]int{start, i})
				start = -1
			}
			continue
		}
		switch {
		case start < 0:
			start = i
		case isUpperASCII(c) && (!isUpperASCII(s[i-1]) || i+1 < len(s) && isLowerASCII(s[i+1])):
			words = append(words, [2]int{start, i})
			start = i
		}
	}
	if start >= 0 {
		words = append(words, [2]int{start, len(s)})
	}
	return words
}

func isUpperASCII(c byte) bool { return 'A' <= c && c <= 'Z' }
func isLowerASCII(c byte) bool { return 'a' <= c && c <= 'z' }
func isAlnumASCII(c byte) bool { return isUpperASCII(c) || isLowerASCII(c) || '0' <= c && c <= '9' }

func lowerASCII(c byte) byte {
	if isUpperASCII(c) {
		return c + 'a' - 'A'
	}
	return c
}
