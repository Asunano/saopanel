package panelnav

// defaultPages is the navigation the shipped panel exposes, in sidebar order.
//
// Every page the panel offers is listed here, including the pages whose backend
// module P7 deletes: the page survives because it only talks to the BFF/agent
// API, while the module keeps its abilities/tools for as long as it exists.
// Paths and components mirror the routes the modules declared before the
// decoupling; nothing here may be invented or renamed without a UI change.
//
// The sequence is the order the sidebar has always used and is returned
// verbatim by /api/modules. Do not sort by Order: the declared orders are not
// ascending (appstore and system both say 20), so sorting would move pages.
var defaultPages = []Page{
	{Key: "dashboard", Path: "/dashboard", Component: "home", Title: "首页", Icon: "home", Order: 10, Group: "概览", Enabled: true},
	{Key: "monitor", Path: "/monitor", Component: "monitor", Title: "监控", Icon: "speedometer", Order: 30, Group: "概览", Enabled: true},
	{Key: "site", Path: "/site", Component: "site", Title: "网站", Icon: "globe", Order: 110, Group: "站点", Enabled: true},
	{Key: "appstore", Path: "/appstore", Component: "appstore", Title: "应用商店", Icon: "apps", Order: 20, Group: "站点", Enabled: true},
	{Key: "database", Path: "/database", Component: "database", Title: "数据库", Icon: "database", Order: 130, Group: "站点", Enabled: true},
	{Key: "docker", Path: "/docker", Component: "docker", Title: "容器", Icon: "box", Order: 120, Group: "站点", Enabled: true},
	{Key: "file", Path: "/file", Component: "file", Title: "文件", Icon: "folder", Order: 60, Group: "运维", Enabled: true},
	{Key: "logs", Path: "/logs", Component: "logs", Title: "日志", Icon: "file-text", Order: 70, Group: "运维", Enabled: true},
	{Key: "cron", Path: "/cron", Component: "cron", Title: "计划任务", Icon: "clock", Order: 100, Group: "运维", Enabled: true},
	{Key: "terminal", Path: "/terminal", Component: "terminal", Title: "终端", Icon: "terminal", Order: 40, Group: "系统", Enabled: true},
	{Key: "security", Path: "/security", Component: "security", Title: "安全", Icon: "shield", Order: 140, Group: "安全", Enabled: true},
	{Key: "system", Path: "/system", Component: "system", Title: "系统", Icon: "cpu", Order: 20, Group: "系统", Enabled: true},
	{Key: "ai", Path: "/ai", Component: "ai", Title: "AI助手", Icon: "sparkles", Order: 80, Group: "智能", Enabled: true},
	{Key: "settings", Path: "/settings", Component: "settings", Title: "设置", Icon: "settings", Order: 50, Group: "系统", Enabled: true},
}

var defaultCatalog = mustCatalog(defaultPages)

// Default returns the shipped catalog. It is immutable; Pages returns a copy.
func Default() *Catalog { return defaultCatalog }

func mustCatalog(pages []Page) *Catalog {
	c, err := New(pages)
	if err != nil {
		// A broken static catalog is a build-time defect, not a runtime
		// condition: failing at startup is better than serving a partial menu.
		panic("panelnav: invalid default catalog: " + err.Error())
	}
	return c
}
