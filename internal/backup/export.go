package backup

import (
	"net/http"

	"wayfinder/internal/apiregistry"
	"wayfinder/internal/model"
	"wayfinder/internal/settings"
)

const (
	// backupFormat 备份文件的格式标识。
	backupFormat = "wayfinder-backup"
	// backupVersion 当前备份格式版本。
	backupVersion = 1
	// keySchemaVersion 备份 settings 里记录设置结构版本的键。
	keySchemaVersion = "schemaVersion"
)

// optional 可选部分及其勾选项。订阅分享依附于订阅,随「订阅」一起导出与恢复。
// 不在表里的部分(节点组、分流、DNS、透明代理、测速、内核、面板)总是包含。
var optional = map[settings.Section]func(model.BackupScope) bool{
	settings.SectionSubscriptions: func(s model.BackupScope) bool { return s.Subscriptions },
	settings.SectionShareLinks:    func(s model.BackupScope) bool { return s.Subscriptions },
	settings.SectionChains:        func(s model.BackupScope) bool { return s.Chains },
	settings.SectionTerminals:     func(s model.BackupScope) bool { return s.Terminals },
	settings.SectionSharedServers: func(s model.BackupScope) bool { return s.SharedServers },
}

// included 报告某部分在给定范围下是否进入备份。
func included(s settings.Section, scope model.BackupScope) bool {
	if pick, ok := optional[s]; ok {
		return pick(scope)
	}
	return true
}

// partTargets 备份能携带的部分 → 文档里对应字段的指针。鉴权数据与 Revision 不在其中,永不进入备份。
func partTargets(d *settings.Document) map[settings.Section]any {
	return map[settings.Section]any{
		settings.SectionSubscriptions: &d.Subscriptions,
		settings.SectionGroups:        &d.Groups,
		settings.SectionRouting:       &d.Routing,
		settings.SectionTerminals:     &d.Terminals,
		settings.SectionChains:        &d.Chains,
		settings.SectionSharedServers: &d.SharedServers,
		settings.SectionShareLinks:    &d.ShareLinks,
		settings.SectionDNS:           &d.DNS,
		settings.SectionTProxy:        &d.TProxy,
		settings.SectionProbe:         &d.Probe,
		settings.SectionKernel:        &d.Kernel,
		settings.SectionPanel:         &d.Panel,
	}
}

// exportSettings 按范围输出备份的 settings 对象。内核管理接口密钥置空(恢复时保留本机现值);
// 订阅地址、节点内容、共享网络用户密码等原样保留,否则恢复后不能用。
func exportSettings(doc *settings.Document, scope model.BackupScope) ([]byte, error) {
	d := *doc
	d.Kernel.ClashAPISecret = ""
	// 输出按当前的 Go 类型编码,结构即当前版本。
	out := map[string]any{keySchemaVersion: settings.SchemaVersion}
	for s, v := range partTargets(&d) {
		if included(s, scope) {
			out[string(s)] = v
		}
	}
	return apiregistry.Marshal(out)
}

func exportBackup(w http.ResponseWriter, r *http.Request) error {
	var req model.BackupExportRequest
	if err := apiregistry.DecodeJSON(r, &req); err != nil {
		return err
	}
	store, err := openStore(r.Context())
	if err != nil {
		return err
	}
	doc, err := store.Load(r.Context())
	if err != nil {
		return err
	}
	raw, err := exportSettings(doc, req.Include)
	if err != nil {
		return err
	}
	return apiregistry.OK(w, model.BackupFile{
		Format:    backupFormat,
		Version:   backupVersion,
		CreatedAt: now().UTC(),
		Include:   req.Include,
		Settings:  raw,
	})
}
