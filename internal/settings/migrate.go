package settings

// 设置文件的结构版本升级(存储实现的一部分)。
//
// migrations[v] 把结构版本 v 的文件内容改写为 v+1(包括把 schemaVersion 改成 v+1)。打开存储时若文件的
// schemaVersion 低于当前 SchemaVersion,按版本逐级执行,升级前把原文件另存为 settings.json.v<旧版本>.bak,
// 升级结果随即写回 settings.json。当前结构版本为 3:从 2 升级时保留原设置、补空的严格设备列表；从 1 升级时补线路标记、缺省常用网站,
// 并把「从节点名识别倍率」设为开。document.go 里的 SchemaVersion 再递增时,在这里补上对应版本的迁移
// (新增部分的出厂默认值用 ApplyDefaults 填,已有的用户数据保持不动)。

import (
	"encoding/json/jsontext"
	json "encoding/json/v2"
	"fmt"

	"wayfinder/internal/model"
)

func init() {
	migrations[1] = migrateV1
	migrations[2] = migrateV2
}

// migration 把一个结构版本的文件内容改写为下一个版本。
type migration func(raw []byte) ([]byte, error)

// migrations 按起始版本登记的迁移表。
var migrations = map[int]migration{}

// runMigrations 从 from 逐级升级到 to;每一步之后核对 schemaVersion 确为下一版本。
func runMigrations(raw []byte, from, to int, table map[int]migration) ([]byte, error) {
	for v := from; v < to; v++ {
		step, ok := table[v]
		if !ok {
			return nil, fmt.Errorf("没有从结构版本 %d 升级的迁移", v)
		}
		out, err := step(raw)
		if err != nil {
			return nil, fmt.Errorf("从结构版本 %d 升级：%w", v, err)
		}
		if got, ok := readSchemaVersion(out); !ok || got != v+1 {
			return nil, fmt.Errorf("从结构版本 %d 升级后 schemaVersion 应为 %d", v, v+1)
		}
		raw = out
	}
	return raw, nil
}

// migrateV1 把结构版本 1 的文件改写成版本 2。
func migrateV1(raw []byte) ([]byte, error) {
	var parts map[string]jsontext.Value
	if err := json.Unmarshal(raw, &parts); err != nil || parts == nil {
		return nil, fmt.Errorf("不是对象")
	}
	if err := UpgradeSchema1(parts); err != nil {
		return nil, err
	}
	return json.Marshal(parts, json.Deterministic(true))
}

// UpgradeSchema1 把结构版本 1 的各部分改写成版本 2。备份恢复与设置文件升级共用。
// 节点组在前、链式代理在后补线路标记;面板里还没有 sites 时填入缺省网站;订阅的倍率识别开关设为开。
func UpgradeSchema1(parts map[string]jsontext.Value) error {
	doc := &Document{}
	if raw, ok := parts["groups"]; ok {
		if err := json.Unmarshal(raw, &doc.Groups, fileUnmarshalOpts); err != nil {
			return err
		}
	}
	if raw, ok := parts["chains"]; ok {
		if err := json.Unmarshal(raw, &doc.Chains, fileUnmarshalOpts); err != nil {
			return err
		}
	}
	FillMissingMarks(doc)
	if _, ok := parts["groups"]; ok {
		raw, err := json.Marshal(doc.Groups)
		if err != nil {
			return err
		}
		parts["groups"] = raw
	}
	if _, ok := parts["chains"]; ok {
		raw, err := json.Marshal(doc.Chains)
		if err != nil {
			return err
		}
		parts["chains"] = raw
	}
	if raw, ok := parts["subscriptions"]; ok {
		var subs []model.Subscription
		if err := json.Unmarshal(raw, &subs, fileUnmarshalOpts); err != nil {
			return err
		}
		for i := range subs {
			subs[i].RecognizeRate = true
		}
		out, err := json.Marshal(subs)
		if err != nil {
			return err
		}
		parts["subscriptions"] = out
	}
	if raw, ok := parts["panel"]; ok {
		var panel map[string]jsontext.Value
		if err := json.Unmarshal(raw, &panel); err != nil || panel == nil {
			return err
		}
		if _, ok := panel["sites"]; !ok {
			sites, err := json.Marshal(DefaultWatchSites())
			if err != nil {
				return err
			}
			panel["sites"] = sites
			out, err := json.Marshal(panel)
			if err != nil {
				return err
			}
			parts["panel"] = out
		}
	}
	ver, err := json.Marshal(2)
	if err != nil {
		return err
	}
	parts["schemaVersion"] = ver
	return nil
}

// migrateV2 不从旧结构启用新的安全敏感设置。
func migrateV2(raw []byte) ([]byte, error) {
	var parts map[string]jsontext.Value
	if err := json.Unmarshal(raw, &parts); err != nil || parts == nil {
		return nil, fmt.Errorf("不是对象")
	}
	parts["schemaVersion"] = jsontext.Value("3")
	parts["strictDevices"] = jsontext.Value("[]")
	return json.Marshal(parts, json.Deterministic(true))
}
