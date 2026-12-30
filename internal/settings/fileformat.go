package settings

// 设置文件格式(存储实现的一部分)。
//
// 文件内容就是 Document 的 JSON:encoding/json/v2 编码,确定性输出、两格缩进、末尾换行。
// 读取是严格的:字段名大小写须一致,不允许重复字段与非法 UTF-8;出现当前结构不认识的字段,
// 或 schemaVersion 高于本版本支持的结构版本,都视为来自更新版本的面板,拒绝使用且不改动文件。
// 不是合法 JSON、被截断、缺少有效的 schemaVersion、字段类型不符,都算文件无法使用(由存储改用备份)。
//
// 变化检测按部分比较:整份文档编码后拆成各顶层成员,记下每个成员 JSON 片段的 SHA-256,逐部分比对。
// Section 的取值就是 Document 对应字段的 JSON 名;json/v2 把 nil 切片与空切片编码成同样的结果
// (都是 [],带 omitempty 的都省略),所以比较时两者视为相同。
//
// 列表字段:读回与写入前都把 nil 列表补成空切片(含嵌套结构体与列表元素里的),内存里一律是空切片而不是 nil;
// 文件里不带 omitempty 的列表写成 [],带 omitempty 的空列表省略、读回后同样补成空切片,
// 所以写入前与读回的文档深度相等。

import (
	"crypto/sha256"
	"encoding/json/jsontext"
	json "encoding/json/v2"
	"errors"
	"fmt"
	"reflect"
)

var (
	fileMarshalOpts   = json.JoinOptions(json.Deterministic(true), jsontext.WithIndent("  "))
	fileUnmarshalOpts = json.RejectUnknownMembers(true)
)

// sectionHashes 顶层成员名 → 该成员 JSON 片段的 SHA-256。
type sectionHashes map[string][sha256.Size]byte

// encodeDocument 按文件格式编码。
func encodeDocument(doc *Document) ([]byte, error) {
	raw, err := json.Marshal(doc, fileMarshalOpts)
	if err != nil {
		return nil, fmt.Errorf("设置编码失败：%s", describeDecodeError(err))
	}
	return append(raw, '\n'), nil
}

// hashSections 把编码好的文档拆成顶层成员,算出各成员的摘要。
func hashSections(raw []byte) (sectionHashes, error) {
	var m map[string]jsontext.Value
	if err := json.Unmarshal(raw, &m); err != nil {
		return nil, fmt.Errorf("设置编码结果不合法：%s", describeDecodeError(err))
	}
	out := make(sectionHashes, len(m))
	for name, v := range m {
		out[name] = sha256.Sum256(v)
	}
	return out, nil
}

// changedSections 按 AllSections 的顺序列出内容不同的部分。
func changedSections(old, cur sectionHashes) []Section {
	var out []Section
	for _, s := range AllSections {
		if old[string(s)] != cur[string(s)] {
			out = append(out, s)
		}
	}
	return out
}

// unusableError 文件内容无法使用:不是合法 JSON、被截断、缺少有效的结构版本或字段类型不符。
type unusableError struct {
	name   string
	reason string
}

func (e *unusableError) Error() string {
	return fmt.Sprintf("设置文件 %s 无法使用：%s", e.name, e.reason)
}

// newerFileError 文件来自更新版本的面板:结构版本更高,或含当前结构不认识的字段。
type newerFileError struct {
	fieldSince int // declared schema predates a recognized field
	name       string
	version    int    // 文件的结构版本
	supported  int    // 本版本支持的结构版本
	field      string // 不认识的字段(JSON 指针);为空表示是结构版本更高
}

func (e *newerFileError) Error() string {
	if e.fieldSince != 0 {
		return fmt.Sprintf("设置文件 %s 的结构版本 %d 与字段 %s 不匹配（该字段从第 %d 版起支持）；请核对原始备份，文件未改动", e.name, e.version, e.field, e.fieldSince)
	}
	if e.field != "" {
		return fmt.Sprintf("设置文件 %s 含本版本不认识的字段 %s，可能来自更新版本的面板；请升级面板后再试，文件未改动", e.name, e.field)
	}
	return fmt.Sprintf("设置文件 %s 来自更新版本的面板（结构版本 %d，本版本支持 %d）；请升级面板后再试，文件未改动", e.name, e.version, e.supported)
}

// decodeDocument 读取文件内容:核对结构版本,低于 target 时按迁移表逐级升级,再严格解码并补齐空列表。
// 返回文档与文件原来的结构版本。错误为 *unusableError、*newerFileError 或升级失败。
func decodeDocument(raw []byte, name string, target int, table map[int]migration) (*Document, int, error) {
	if v := jsontext.Value(raw); !v.IsValid() || v.Kind() != '{' {
		return nil, 0, &unusableError{name: name, reason: "不是合法的 JSON 对象（可能被截断）"}
	}
	from, ok := readSchemaVersion(raw)
	if !ok {
		return nil, 0, &unusableError{name: name, reason: "缺少有效的 schemaVersion"}
	}
	if from > target {
		return nil, from, &newerFileError{name: name, version: from, supported: target}
	}
	if from < 3 {
		// strictDevices was introduced in v3. A mixed legacy header would
		// otherwise pass the current-type probe, then migrateV2 erases it.
		// Inspect presence before typed decode, including explicit null.
		var legacy struct {
			StrictDevices jsontext.Value `json:"strictDevices"`
		}
		if err := json.Unmarshal(raw, &legacy); err != nil {
			return nil, from, fmt.Errorf("无法核对设置文件结构版本：%s", describeDecodeError(err))
		}
		if len(legacy.StrictDevices) != 0 {
			return nil, from, &newerFileError{name: name, version: from, supported: target, field: "/strictDevices", fieldSince: 3}
		}
	}
	if from >= 3 {
		var head struct {
			StrictDevices []struct {
				Failover jsontext.Value `json:"failover"`
			} `json:"strictDevices"`
		}
		if e := json.Unmarshal(raw, &head); e != nil {
			return nil, from, &unusableError{name: name, reason: describeDecodeError(e)}
		}
		for i, d := range head.StrictDevices {
			if len(d.Failover) == 0 {
				continue
			}
			var v struct {
				Version uint8 `json:"version"`
			}
			if d.Failover.Kind() != '{' || json.Unmarshal(d.Failover, &v) != nil || v.Version != 1 {
				return nil, from, &newerFileError{name: name, version: from, supported: target, field: fmt.Sprintf("/strictDevices/%d/failover/version", i)}
			}
		}
	}
	if from < target {
		// 类型对不上的旧文件按无法使用处理,不把它当成升级失败。
		probe := new(Document)
		if err := json.Unmarshal(raw, probe, fileUnmarshalOpts); err != nil {
			var se *json.SemanticError
			if errors.As(err, &se) && errors.Is(err, json.ErrUnknownName) {
				return nil, from, &newerFileError{name: name, version: from, supported: target, field: pointerOf(se.JSONPointer)}
			}
			return nil, from, &unusableError{name: name, reason: describeDecodeError(err)}
		}
		up, err := runMigrations(raw, from, target, table)
		if err != nil {
			return nil, from, fmt.Errorf("设置文件 %s 升级失败：%w", name, err)
		}
		raw = up
	}
	doc := new(Document)
	if err := json.Unmarshal(raw, doc, fileUnmarshalOpts); err != nil {
		var se *json.SemanticError
		if errors.As(err, &se) && errors.Is(err, json.ErrUnknownName) {
			return nil, from, &newerFileError{name: name, version: from, supported: target, field: pointerOf(se.JSONPointer)}
		}
		return nil, from, &unusableError{name: name, reason: describeDecodeError(err)}
	}
	doc.SchemaVersion = target
	normalizeLists(doc)
	return doc, from, nil
}

// readSchemaVersion 读出 schemaVersion;缺失、类型不对或小于 1 时 ok 为 false。
func readSchemaVersion(raw []byte) (int, bool) {
	var head struct {
		SchemaVersion *int `json:"schemaVersion"`
	}
	if err := json.Unmarshal(raw, &head); err != nil || head.SchemaVersion == nil || *head.SchemaVersion < 1 {
		return 0, false
	}
	return *head.SchemaVersion, true
}

// describeDecodeError 给出编解码错误的位置与种类,不带出错的值本身(可能是密码、订阅地址)。
func describeDecodeError(err error) string {
	var se *json.SemanticError
	if errors.As(err, &se) {
		if se.GoType != nil {
			return fmt.Sprintf("%s 处的值不能按 %s 读取", pointerOf(se.JSONPointer), se.GoType)
		}
		return fmt.Sprintf("%s 处的值不合法", pointerOf(se.JSONPointer))
	}
	var syn *jsontext.SyntacticError
	if errors.As(err, &syn) {
		return fmt.Sprintf("%s 处格式错误（第 %d 字节）", pointerOf(syn.JSONPointer), syn.ByteOffset)
	}
	return "内容不合法"
}

func pointerOf(p jsontext.Pointer) string {
	if p == "" {
		return "/"
	}
	return string(p)
}

// normalizeLists 把文档里的 nil 列表补成空切片,递归处理嵌套的结构体、列表元素与指针。
func normalizeLists(doc *Document) {
	fixLists(reflect.ValueOf(doc).Elem())
}

func fixLists(v reflect.Value) {
	switch v.Kind() {
	case reflect.Pointer:
		if !v.IsNil() {
			fixLists(v.Elem())
		}
	case reflect.Slice, reflect.Array:
		switch v.Type().Elem().Kind() {
		case reflect.Struct, reflect.Pointer, reflect.Slice, reflect.Array:
			for i := range v.Len() {
				fixLists(v.Index(i))
			}
		}
	case reflect.Struct:
		t := v.Type()
		if hasUnexportedField(t) {
			return // time.Time 之类不是设置结构
		}
		for i := range t.NumField() {
			fv := v.Field(i)
			// 字节切片(如 json.RawMessage)不是列表,保持原样。
			if fv.Kind() == reflect.Slice && fv.IsNil() && fv.Type().Elem().Kind() != reflect.Uint8 {
				fv.Set(reflect.MakeSlice(fv.Type(), 0, 0))
			}
			fixLists(fv)
		}
	}
}
