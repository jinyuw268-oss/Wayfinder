package main

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"sort"
)

var (
	versionRE = regexp.MustCompile(`^[0-9A-Za-z.+-]+$`)
	commitRE  = regexp.MustCompile(`^[0-9a-f]{7,40}$`)
	sha256RE  = regexp.MustCompile(`^[0-9a-f]{64}$`)
	// kernelVersionRE Wayfinder 内核的版本串:<上游版本>-wayfinder.<修订号>,修订号从 1 起(0 只有构建骨架,
	// 上游原样构建是 -wayfinder.upstream,都不发货)。
	kernelVersionRE = regexp.MustCompile(`^[0-9]+\.[0-9]+\.[0-9]+-wayfinder\.[1-9][0-9]*$`)
)

// relFile 目录里的一个普通文件:相对路径(正斜杠)与大小。
type relFile struct {
	Path string
	Size int64
}

// listFiles 递归列出 root 下的普通文件,按相对路径的字节序排序;遇到符号链接等其他类型即报错。
func listFiles(root string) ([]relFile, error) {
	var out []relFile
	err := filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if p == root || d.IsDir() {
			return nil
		}
		rel, err := filepath.Rel(root, p)
		if err != nil {
			return err
		}
		rel = filepath.ToSlash(rel)
		if !d.Type().IsRegular() {
			return fmt.Errorf("%s：只支持普通文件与目录", rel)
		}
		info, err := d.Info()
		if err != nil {
			return err
		}
		out = append(out, relFile{Path: rel, Size: info.Size()})
		return nil
	})
	sort.Slice(out, func(i, j int) bool { return out[i].Path < out[j].Path })
	return out, err
}

func fileSHA256(p string) (string, error) {
	f, err := os.Open(p)
	if err != nil {
		return "", err
	}
	defer f.Close()
	h := sha256.New()
	if _, err := io.Copy(h, f); err != nil {
		return "", err
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}

// encodeJSON 两空格缩进、不转义 HTML 字符、末尾换行。
func encodeJSON(v any) ([]byte, error) {
	var b bytes.Buffer
	enc := json.NewEncoder(&b)
	enc.SetEscapeHTML(false)
	enc.SetIndent("", "  ")
	if err := enc.Encode(v); err != nil {
		return nil, err
	}
	return b.Bytes(), nil
}

// decodeStrict 不允许未知字段与多余内容。
func decodeStrict(data []byte, v any) error {
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.DisallowUnknownFields()
	if err := dec.Decode(v); err != nil {
		return err
	}
	if _, err := dec.Token(); !errors.Is(err, io.EOF) {
		return errors.New("JSON 之后还有多余内容")
	}
	return nil
}

func readJSONFile(p string, v any) error {
	data, err := os.ReadFile(p)
	if err != nil {
		return err
	}
	if err := decodeStrict(data, v); err != nil {
		return fmt.Errorf("%s:%w", filepath.Base(p), err)
	}
	return nil
}

func writeJSONFile(p string, v any) error {
	data, err := encodeJSON(v)
	if err != nil {
		return err
	}
	return os.WriteFile(p, data, 0o644)
}

// required 检查必填的字符串参数。
func required(pairs ...string) error {
	var missing []string
	for i := 0; i+1 < len(pairs); i += 2 {
		if pairs[i+1] == "" {
			missing = append(missing, "-"+pairs[i])
		}
	}
	if len(missing) > 0 {
		return fmt.Errorf("缺少参数 %v", missing)
	}
	return nil
}
