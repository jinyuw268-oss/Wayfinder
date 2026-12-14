package migrate

import (
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strconv"
	"strings"

	"wayfinder/internal/model"
	"wayfinder/packaging/migrate/sqlitefile"
)

// configPrefix 旧面板界面偏好的命名空间。
const configPrefix = "config/"

// 旧数据命名空间里用来认出前缀的两个条目:同时有 <前缀>subscriptions 与 <前缀>profile 的前缀即为旧数据。
const (
	keySubscriptions = "subscriptions"
	keyProfile       = "profile"
)

// errStillWriting 旧面板仍在写数据库(库文件旁有回滚日志或预写日志,或读取期间文件变了)。
const errStillWriting = "旧面板仍在写数据库，请先停止旧面板再迁移"

// legacySource 识别出的一份旧数据。
type legacySource struct {
	// path 数据库文件路径。
	path string
	// table 键值表名。
	table string
	// kv 键值表的全部文本条目。
	kv map[string]string
	// prefix 旧数据命名空间前缀(可能为空串)。前缀里带旧产品名,任何输出都不包含它。
	prefix string
	// nonText 值不是文本的键。
	nonText []string
	// tables 库里其余的表(不迁移)。
	tables []string
}

// get 取旧数据命名空间里的条目。
func (s *legacySource) get(name string) (string, bool) {
	v, ok := s.kv[s.prefix+name]
	return v, ok
}

// locate 找到并读取旧数据:path 可以是数据库文件,也可以是旧数据目录(只看目录第一层的普通文件)。
func locate(path string) (*legacySource, error) {
	st, err := os.Stat(path)
	switch {
	case errors.Is(err, fs.ErrNotExist):
		return nil, model.Errorf(model.CodeNotFound, "找不到 %s", path)
	case err != nil:
		return nil, model.Errorf(model.CodeInternal, "读不了 %s:%v", path, err)
	case st.IsDir():
		return locateInDir(path)
	case !st.Mode().IsRegular():
		return nil, model.Errorf(model.CodeBadRequest, "%s 不是普通文件", path)
	}
	src, err := readSource(path)
	if err != nil {
		return nil, err
	}
	if src == nil {
		return nil, model.Errorf(model.CodeNotFound, "%s 里没有旧面板的数据", path)
	}
	return src, nil
}

func locateInDir(dir string) (*legacySource, error) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil, model.Errorf(model.CodeInternal, "读不了目录 %s:%v", dir, err)
	}
	var found []*legacySource
	var firstErr error
	for _, e := range entries {
		name := e.Name()
		if !e.Type().IsRegular() || isSideFile(name) {
			continue
		}
		p := filepath.Join(dir, name)
		if ok, err := hasMagic(p); err != nil || !ok {
			continue
		}
		src, err := readSource(p)
		if err != nil {
			var me *model.Error
			if errors.As(err, &me) && me.Code == model.CodeConflict {
				return nil, err
			}
			if firstErr == nil {
				firstErr = err
			}
			continue
		}
		if src != nil {
			found = append(found, src)
		}
	}
	switch len(found) {
	case 0:
		if firstErr != nil {
			return nil, firstErr
		}
		return nil, model.Errorf(model.CodeNotFound, "目录 %s 里没有找到旧面板的数据库", dir)
	case 1:
		return found[0], nil
	}
	names := make([]string, len(found))
	for i, s := range found {
		names[i] = filepath.Base(s.path)
	}
	return nil, model.Errorf(model.CodeBadRequest, "目录 %s 里有多个旧面板数据库（%s），请直接指定其中一个文件",
		dir, strings.Join(names, "、"))
}

// isSideFile 数据库旁边的日志与共享内存文件。
func isSideFile(name string) bool {
	return strings.HasSuffix(name, "-journal") || strings.HasSuffix(name, "-wal") || strings.HasSuffix(name, "-shm")
}

func hasMagic(path string) (bool, error) {
	f, err := os.Open(path)
	if err != nil {
		return false, err
	}
	defer f.Close()
	buf := make([]byte, len(sqlitefile.Magic))
	if _, err := io.ReadFull(f, buf); err != nil {
		return false, nil
	}
	return string(buf) == sqlitefile.Magic, nil
}

// pendingSideFile 返回库文件旁边非空的回滚日志或预写日志;没有时返回空串。
func pendingSideFile(path string) string {
	for _, suffix := range []string{"-journal", "-wal"} {
		if st, err := os.Stat(path + suffix); err == nil && st.Size() > 0 {
			return filepath.Base(path + suffix)
		}
	}
	return ""
}

// readSource 读取一个数据库文件;不是旧面板的数据时返回 nil, nil。
func readSource(path string) (*legacySource, error) {
	if side := pendingSideFile(path); side != "" {
		return nil, model.Errorf(model.CodeConflict, "%s（%s 旁边有 %s）", errStillWriting, filepath.Base(path), side)
	}
	before, err := os.Stat(path)
	if err != nil {
		return nil, model.Errorf(model.CodeInternal, "读不了 %s:%v", path, err)
	}
	src, err := readDatabase(path)
	if err != nil {
		return nil, err
	}
	after, err := os.Stat(path)
	if err != nil {
		return nil, model.Errorf(model.CodeInternal, "读不了 %s:%v", path, err)
	}
	if side := pendingSideFile(path); side != "" || !sameVersion(before, after) {
		return nil, model.Errorf(model.CodeConflict, "%s（读取期间 %s 有改动）", errStillWriting, filepath.Base(path))
	}
	return src, nil
}

func sameVersion(a, b fs.FileInfo) bool {
	return a.Size() == b.Size() && a.ModTime().Equal(b.ModTime())
}

func readDatabase(path string) (*legacySource, error) {
	db, err := sqlitefile.Open(path)
	if err != nil {
		return nil, dbError(path, err)
	}
	defer db.Close()
	tables, err := db.Tables()
	if err != nil {
		return nil, dbError(path, err)
	}
	var found []*legacySource
	var others []string
	for _, t := range tables {
		if strings.HasPrefix(strings.ToLower(t.Name), "sqlite_") {
			continue
		}
		keyCol, valCol := column(t, "key"), column(t, "value")
		if keyCol < 0 || valCol < 0 || t.WithoutRowid || t.Virtual {
			others = append(others, t.Name)
			continue
		}
		src, err := readKV(db, t, keyCol, valCol)
		if err != nil {
			return nil, dbError(path, err)
		}
		if src == nil {
			others = append(others, t.Name)
			continue
		}
		src.path = path
		found = append(found, src)
	}
	switch len(found) {
	case 0:
		return nil, nil
	case 1:
		found[0].tables = others
		return found[0], nil
	}
	names := make([]string, len(found))
	for i, s := range found {
		names[i] = s.table
	}
	return nil, model.Errorf(model.CodeBadRequest, "%s 里有多张表像旧面板的数据（%s），无法确定用哪一张",
		filepath.Base(path), strings.Join(names, "、"))
}

// dbError 把读取器的错误换算成统一错误码;已经是统一错误的原样返回。
func dbError(path string, err error) error {
	var me *model.Error
	if errors.As(err, &me) {
		return err
	}
	base := filepath.Base(path)
	switch {
	case errors.Is(err, sqlitefile.ErrNotDatabase):
		return model.Errorf(model.CodeBadRequest, "%s 不是 SQLite 数据库文件", base)
	case errors.Is(err, sqlitefile.ErrUnsupported):
		return model.Errorf(model.CodeNotSupported, "%s:%v", base, err)
	case errors.Is(err, sqlitefile.ErrCorrupt):
		return model.Errorf(model.CodeBadRequest, "%s:%v", base, err)
	}
	return model.Errorf(model.CodeInternal, "读取 %s 失败：%v", base, err)
}

func column(t sqlitefile.Table, name string) int {
	return slices.IndexFunc(t.Columns, func(c string) bool { return strings.EqualFold(c, name) })
}

// readKV 读出键值表;表里没有旧数据命名空间时返回 nil, nil。
func readKV(db *sqlitefile.DB, t sqlitefile.Table, keyCol, valCol int) (*legacySource, error) {
	kv := map[string]string{}
	var nonText []string
	err := db.Rows(t, func(_ int64, row []sqlitefile.Value) error {
		key, ok := row[keyCol].Text()
		if !ok {
			return nil
		}
		v := row[valCol]
		switch v.Kind {
		case sqlitefile.KindText:
			kv[key] = string(v.Bytes)
		case sqlitefile.KindInteger:
			kv[key] = strconv.FormatInt(v.Int, 10)
		case sqlitefile.KindFloat:
			kv[key] = strconv.FormatFloat(v.Float, 'g', -1, 64)
		default:
			nonText = append(nonText, key)
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	prefixes := findPrefixes(kv)
	switch len(prefixes) {
	case 0:
		return nil, nil
	case 1:
	default:
		return nil, model.Errorf(model.CodeBadRequest, "表 %s 里有 %d 组像旧面板数据的条目，无法确定用哪一组", t.Name, len(prefixes))
	}
	sort.Strings(nonText)
	return &legacySource{table: t.Name, kv: kv, prefix: prefixes[0], nonText: nonText}, nil
}

// findPrefixes 按结构认出旧数据的命名空间前缀:同时有 <前缀>subscriptions 与 <前缀>profile 的前缀。
// 界面偏好的命名空间 config/ 不算。
func findPrefixes(kv map[string]string) []string {
	var out []string
	for k := range kv {
		p, ok := strings.CutSuffix(k, keySubscriptions)
		if !ok || p == configPrefix {
			continue
		}
		if _, ok := kv[p+keyProfile]; ok {
			out = append(out, p)
		}
	}
	sort.Strings(out)
	return out
}

// describeSource 一行说明:库文件、键值表与条目数(不含命名空间前缀)。
func describeSource(s *legacySource) string {
	return fmt.Sprintf("旧数据库：%s（键值表 %s，共 %d 条）", s.path, s.table, len(s.kv)+len(s.nonText))
}
