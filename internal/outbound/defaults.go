package outbound

import (
	"wayfinder/internal/model"
	"wayfinder/internal/settings"
)

// 出厂默认组的 id。
const (
	// DefaultAutoGroupID「自动选择」:urltest,动态成员,全部订阅。
	DefaultAutoGroupID = "all-auto"
	// DefaultManualGroupID「手动选择」:selector,动态成员,全部订阅。
	DefaultManualGroupID = "all-manual"
)

func init() {
	settings.RegisterDefaults(settings.SectionGroups, func(doc *settings.Document) {
		doc.Groups = defaultGroups()
	})
}

func defaultGroups() []model.Group {
	return []model.Group{
		{
			ID:      DefaultAutoGroupID,
			Name:    "自动选择",
			Type:    model.GroupURLTest,
			Members: model.GroupMembers{Mode: model.MembersDynamic},
			Mark:    &model.LineMark{Color: 0, Number: 1},
		},
		{
			ID:      DefaultManualGroupID,
			Name:    "手动选择",
			Type:    model.GroupSelector,
			Members: model.GroupMembers{Mode: model.MembersDynamic},
			Mark:    &model.LineMark{Color: 1, Number: 2},
		},
	}
}
