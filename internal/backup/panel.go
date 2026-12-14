package backup

import (
	"net/http"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"wayfinder/internal/apiregistry"
	"wayfinder/internal/settings"
)

// 面板设置的可选值。
var (
	panelFonts  = []string{"system", "serif", "mono"}
	panelThemes = []string{"system", "light", "dark"}
)

// panelDefaults 面板设置的出厂默认值:系统字体、随系统配色、系统时区。
func panelDefaults(doc *settings.Document) {
	doc.Panel = settings.Panel{Font: "system", Theme: "system", Sites: settings.DefaultWatchSites()}
}

// validatePanel 校验面板设置,不合法时返回指出字段的 bad_request。
func validatePanel(p settings.Panel) error {
	if !slices.Contains(panelFonts, string(p.Font)) {
		return badRequest("字体（font）须为 system、serif 或 mono")
	}
	if !slices.Contains(panelThemes, string(p.Theme)) {
		return badRequest("配色（theme）须为 system、light 或 dark")
	}
	if p.TimeZone != "" {
		// "Local" 不是 IANA 时区名;用系统时区请留空。
		if _, err := time.LoadLocation(p.TimeZone); err != nil || p.TimeZone == "Local" {
			return badRequest("时区（timeZone）须为空或 IANA 时区名，如 Asia/Shanghai")
		}
	}
	return validateSites(p.Sites)
}

func validateSites(sites []settings.WatchSite) error {
	if len(sites) > 8 {
		return badRequest("常用网站（sites）最多 8 个")
	}
	for i, s := range sites {
		name := strings.TrimSpace(s.Name)
		if n := utf8.RuneCountInString(name); n < 1 || n > 20 {
			return badRequest("第 %d 个常用网站的名称须为 1 到 20 个字", i+1)
		}
		if !settings.ValidWatchURL(s.URL) {
			return badRequest("第 %d 个常用网站的网址须为带主机的 http 或 https", i+1)
		}
	}
	return nil
}

func getPanel(w http.ResponseWriter, r *http.Request) error {
	store, err := openStore(r.Context())
	if err != nil {
		return err
	}
	doc, err := store.Load(r.Context())
	if err != nil {
		return err
	}
	return apiregistry.OK(w, doc.Panel)
}

// putPanel 整体替换面板设置。面板设置只影响界面,不下发内核。
func putPanel(w http.ResponseWriter, r *http.Request) error {
	var p settings.Panel
	if err := apiregistry.DecodeJSON(r, &p); err != nil {
		return err
	}
	if err := validatePanel(p); err != nil {
		return err
	}
	store, err := openStore(r.Context())
	if err != nil {
		return err
	}
	doc, err := store.Update(r.Context(), func(doc *settings.Document) error {
		doc.Panel = p
		return nil
	})
	if err != nil {
		return err
	}
	return apiregistry.OK(w, doc.Panel)
}
