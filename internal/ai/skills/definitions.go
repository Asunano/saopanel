package skills

// The shipped scenarios. A skill is a prompt fragment, a checklist and a tool
// allowlist; internal/ai/exec implements the executable half (P9-6).
//
// Tool patterns follow the registry names. A pattern that matches nothing is
// harmless to Filter, but a shipped one would still claim ownership of a
// capability the panel cannot offer, so dead patterns are not kept. A scenario
// with no patterns is prompt-only: it hides nothing when switched off.

// Definitions returns the shipped scenarios. The tool patterns follow the
// registry names that exist: P7-3/P7-4 removed the earlier nouns, and the P0/P1
// work restored logs/system/cron/net/redis plus the site, database, appstore and
// file lifecycle tools under those same namespaces. A pattern that matches
// nothing is harmless to Filter, but a shipped one would still claim ownership
// of a capability the panel cannot offer, so dead patterns are not kept. A
// scenario with no patterns is prompt-only: it hides nothing when switched off.
func Definitions() []Skill {
	return append([]Skill{
		diagnoseSkill(), securitySkill(), deploySkill(), perfSkill(), backupSkill(),
		siteSkill(), appstoreSkill(), dockerSkill(), filesSkill(), databaseSkill(),
	}, opsSkills()...)
}

// The five executable scenarios of P9-6. Each owns only its own namespace, so
// switching one off removes exactly its tools and never another skill's. The
// tools are implemented in internal/ai/exec and reuse the agent's existing v1
// routes; every write is still approved per call.

func siteSkill() Skill {
	return Skill{
		ID: "site", Title: "建站", Enabled: true,
		Description: "问清域名/类型/上游，先查占用与现状，再预览配置、创建站点、绑定证书，并管理版本、备份、证书与回收站。",
		SystemPrompt: "先问清域名、类型（静态/PHP/反代）和上游或根目录；先用 site.list 查域名与 id 是否已被占用，" +
			"已有站点用 site.get 看现状；再用 site.preview 让用户看到将写入的 nginx 配置，确认后再 site.create；" +
			"需要 HTTPS 时再 site.cert.issue；证书状态用 site.cert.get，删除证书用 site.cert.delete，强制 HTTPS/HSTS 用 site.settings（带 expected_version）。" +
			"配置变更可用 site.versions/site.version.get 查看版本并用 site.version.restore 回滚；" +
			"备份用 site.backups/site.backup.get/site.backup.create，site.backup.restore 会覆盖当前站点，执行前必须复述并逐次确认；" +
			"站点删除 site.delete 进回收站（site.trash.list 查看、site.restore 恢复、site.purge 永久清除不可恢复）；" +
			"数据库绑定用 site.databases/site.database.bind/site.database.unbind。" +
			"id 是站点标识（通常就是主域名，如 www.baidu.com 或 106.52.84.51），可省略，由主域名原样派生；" +
			"每一步报告实际返回的配置版本和失败原因，不要重复同一组参数重试。",
		Tools: []string{"site.*"},
		Checklist: []string{
			"先用 site.list 确认域名与将派生的 id 未被占用", "类型与 PHP 版本/上游地址",
			"预览配置并让用户确认", "创建站点（nginx -t 与 reload 由节点完成）",
			"可选：申请证书并验证 HTTPS（site.cert.get 查状态）",
			"改配置前记录版本；回通用 site.versions/version.get/version.restore",
			"恢复备份会覆盖站点：确认恢复点并用 site.backup.restore 逐次确认",
			"删除站点进回收站（site.delete）；彻底清除用 site.purge 需再次确认",
			"绑定/解绑数据库用 site.database.bind/unbind，先读 site.databases",
		},
		OutputTemplate: "站点信息（id/域名/类型/根目录）\n执行结果（预览→创建→证书）\n访问地址\n失败原因与回滚点",
	}
}

func appstoreSkill() Skill {
	return Skill{
		ID: "appstore", Title: "应用安装", Enabled: true,
		Description: "在节点上安装、启停、升级或卸载应用商店程序，并返回后续任务 id。",
		SystemPrompt: "先用 appstore.catalog 找到准确的应用 id 和版本，用 appstore.installed/appstore.get 查已安装状态；" +
			"安装/升级/启停/重启用 appstore.install/upgrade/start/stop/restart，索引刷新用 appstore.refresh；" +
			"卸载用 appstore.uninstall，默认保留数据（keep_data=true），只有用户明确要求删除数据时才关闭；" +
			"安装与升级是排队任务，只能报告 job_id，不要声称已经装好，执行后读取状态再报告结果。",
		Tools: []string{"appstore.*"},
		Checklist: []string{
			"确认应用 id 与节点架构/系统兼容", "用 appstore.installed/get 核对当前安装状态",
			"确认端口与依赖由安装程序处理", "提交安装/升级并跟踪 job_id",
			"卸载默认保留数据；删除数据前再次确认", "执行后读取应用状态再报告结果",
		},
		OutputTemplate: "应用与版本\n安装任务 id\n后续验证步骤\n失败原因",
	}
}

func dockerSkill() Skill {
	return Skill{
		ID: "docker", Title: "容器运维", Enabled: true,
		Description: "拉取镜像、创建容器、按新镜像重建容器。",
		SystemPrompt: "先 docker.ps/docker.inspect 确认现状；拉镜像用 docker.image.pull；" +
			"重建容器（docker.container.update）会删除原容器，参数必须完整并在回复里逐项说明。",
		Tools: []string{"docker.container.*", "docker.image.*"},
		Checklist: []string{
			"确认镜像引用与容器名在允许范围", "端口/环境变量/挂载是否与旧容器一致",
			"拉取新镜像", "重建并确认新容器在运行", "失败时给出恢复原容器的命令",
		},
		OutputTemplate: "变更前状态\n拉取结果\n重建结果\n验证方式\n不可回滚点",
	}
}

func filesSkill() Skill {
	return Skill{
		ID: "files", Title: "文件与附件", Enabled: true,
		Description: "读取对话附件/配置，写入站点页面或创建目录，把附件落到站点目录，解压或打包，" +
			"以及重命名、移动、复制、删除（进回收站）与回收站恢复。",
		SystemPrompt: "附件路径在对话里给出（节点上的绝对路径）。先 files.list/files.read 确认现状与内容；" +
			"写页面用 files.write（默认新建，覆盖已有文件必须传 overwrite:true；路径在站点根目录 $www/<site-id>/ 内，" +
			"写后可用 files.read 校验），建目录用 files.mkdir；" +
			"附件用 files.upload 落地；压缩包用 files.extract 解到目标目录；归档用 files.archive。" +
			"重命名用 files.rename、移动用 files.move、复制用 files.copy（dest 都是完整绝对路径且必须不存在，" +
			"文件和目录都支持），改名前先用 files.list 确认现状；" +
			"删除用 files.delete 会移入面板回收站（不是永久删除），可用 files.trash.list 查看、files.trash.restore 恢复；" +
			"搜索用 files.search，元数据/属性用 files.stat/files.properties，新建空文件用 files.touch；" +
			"改权限/属主用 files.chmod/files.chown（先用 stat/properties 确认当前值与影响）；" +
			"批量操作用 files.rename.batch/files.copy.batch/files.move.batch/files.delete.batch；" +
			"files.delete.permanent 永久删除必须带字面量 confirm 值 DELETE，files.trash.purge 彻底清除回收站条目，两者都不可恢复，执行前必须复述目标并等待用户确认；" +
			"破坏性/不可逆操作前必须向用户复述并等待确认；移动/复制/重命名后列出目标验证。不要写到 /tmp。",
		Tools: []string{"files.*"},
		Checklist: []string{
			"确认附件路径与目标目录在同一节点", "写页面前先用 files.list/files.read 查看现状",
			"改名前先用 files.list 确认源与目标不存在",
			"覆盖已有文件必须传 overwrite:true，路径保持在 $www/<site-id>/ 内", "写入后用 files.read 校验内容",
			"搜索/元数据用 files.search/stat/properties；改权限属主前先读当前属性",
			"删除会进回收站：报告 trash_id/过期时间，需要时用 files.trash.restore 恢复",
			"永久删除/files.trash.purge 不可恢复：需用户复述确认，永久删除传字面量 DELETE",
			"批量操作后列出目标目录验证；破坏性/不可逆操作前先向用户确认",
			"解压前确认目标目录与覆盖风险", "大文件只报告大小与哈希，不把内容塞进回复",
		},
		OutputTemplate: "源与目标\n执行结果\n验证（目录/大小/哈希）\n风险与回滚",
	}
}

func databaseSkill() Skill {
	return Skill{
		ID: "database", Title: "数据库备份", Enabled: true,
		Description: "管理数据库服务器/库/账号/授权/备份，导出导入并从备份恢复。",
		SystemPrompt: "先用 database.list/database.servers/database.server.get 找到 server_id/database_id/backup_id；" +
			"建库/删库用 database.databases/database.create/database.drop，账号与授权用 database.users/users.create/users.drop、database.grants/database.grant/database.grant.revoke，" +
			"改密用 database.password.set（密码不回显）；" +
			"备份是排队任务（database.backup 返回 job_id），备份列表/详情用 database.backups/database.backup.get，恢复用 database.backup.restore，删除用 database.backup.delete。" +
			"drop/恢复/删备份/删账号/撤销授权/改密是破坏性操作，执行前必须复述目标库或账号并等待逐次确认；恢复前先做一次新备份。",
		Tools: []string{"database.*"},
		Checklist: []string{
			"确认目标服务器/库与备份保留策略", "备份并校验 job 成功",
			"恢复前再做一次备份", "删库/删账号/撤销授权/改密前复述目标并逐次确认",
			"账号密码只发送给节点，不在回复中回显", "恢复后验证表数量/关键表",
		},
		OutputTemplate: "目标库与备份\n任务 id\n校验证据\n恢复步骤与风险",
	}
}

func diagnoseSkill() Skill {
	return Skill{
		ID: "diagnose", Title: "故障诊断", Enabled: true,
		Description: "网站 502、访问慢、磁盘满，用日志、系统、网络与站点证据定位根因。",
		SystemPrompt: "按“现象→证据→根因→建议”排查；先用 logs.sources 选日志源，再用 logs.query/logs.tail/logs.errors/logs.summary 与 logs.audit 取证；" +
			"用 system.inventory/services/processes、net.ping/tcp_check/http_probe/dns、site.probe/site.get/site.versions/site.cert.get 与 redis.status/keys/key 核对状态；" +
			"面板自身用 panel.update.status 与 panel.backup_remote.status/objects 只读检查。先读证据再改配置，不要先改配置。",
		Tools: []string{
			"monitor.history", "monitor.alerts.list",
			"logs.*", "net.*", "system.*", "redis.*",
			"site.probe", "site.get", "site.list", "site.versions", "site.version.get", "site.cert.get",
			"panel.update.status", "panel.backup_remote.status", "panel.backup_remote.objects",
		},
		Checklist: []string{
			"确认影响范围与开始时间", "logs.sources 选源，查 errors/query/tail 与审计记录",
			"system 服务/进程/资源与 net.* 连通性/DNS 证据", "site.probe/get/versions/cert.get 与 redis 状态",
			"从日志找到第一条可复现错误", "给出最小修复建议并标注需审批/确认项",
		},
		OutputTemplate: "结论（一句话）\n证据（命令/日志片段）\n根因\n建议修复（风险与回滚）",
	}
}

func securitySkill() Skill {
	return Skill{
		ID: "security", Title: "安全体检", Enabled: true,
		Description: "检查 SSH、防火墙、端口、证书和登录风险，管理受管防火墙规则、转发与后端。",
		SystemPrompt: "只读检查优先（sec.* 查看 SSH/防火墙/端口/证书/登录记录）；发现风险按高/中/低分级，写操作只给预演或逐次审批，不直接执行。" +
			"防火墙高级写操作（sec.firewall.enable/disable、import、takeover、forward.delete、backend/persist/ping）必须先读取现状/预演，" +
			"再按工具要求输入 typed confirm（如 IMPORT FIREWALL RULES、TAKE OVER <target>、目标 id 或主机名），并向用户说明影响的端口、SSH 守卫与回滚方式。",
		Tools: []string{"sec.*"},
		Checklist: []string{
			"SSH 是否允许密码登录/root", "防火墙是否启用、后端与规则是否最小化",
			"公网端口/转发是否必要；只读优先", "高级防火墙写操作先预演并确认 typed confirm 短语",
			"证书是否临期", "登录失败与 2FA 状态",
		},
		OutputTemplate: "风险分级\n高风险（影响/证据/修复）\n中风险\n低风险\n建议执行顺序",
	}
}

func deploySkill() Skill {
	return Skill{
		ID: "deploy", Title: "部署上线", Description: "把新项目或新版本部署到站点。",
		SystemPrompt: "先列出将改动的文件、站点和服务，逐步执行；每一步都要能在失败时回滚。",
		// Prompt-only: the panel tools this scenario used were deleted with
		// their modules, and no current module exposes a deployment editor.
		Tools: nil,
		Checklist: []string{
			"确认运行时与依赖", "备份现有站点/配置", "写入文件并校验",
			"重载服务", "访问验证并保留日志证据",
		},
		OutputTemplate: "部署计划\n执行结果（逐步）\n访问验证\n失败时的回滚点",
	}
}

func perfSkill() Skill {
	return Skill{
		ID: "perf", Title: "性能优化", Description: "定位慢请求、资源瓶颈和慢查询，查看实时概览、历史指标与告警规则。",
		SystemPrompt: "先测量再优化：用 monitor.overview 看实时概览、monitor.history 取时间窗基线，区分 CPU、内存、磁盘、网络和应用层瓶颈；" +
			"规则用 monitor.rule_update，告警渠道用 monitor.channels/channel_create/channel_update/channel_delete 与 monitor.channel_test（写操作逐次审批）。",
		Tools: []string{"monitor.*"},
		Checklist: []string{
			"monitor.overview 与 monitor.history 基线与时间窗", "最慢请求/错误 Top N", "资源瓶颈与配置",
			"规则变更用 monitor.rule_update；渠道变更/测试需审批", "逐项优化并复测",
		},
		OutputTemplate: "瓶颈结论\n证据与指标\n优化项（收益/风险/审批）\n复测结果",
	}
}

func backupSkill() Skill {
	return Skill{
		ID: "backup", Title: "备份恢复", Description: "创建、验证和恢复站点/数据库备份，管理日志轮转与面板自备份。",
		SystemPrompt: "先确认恢复点、保留策略与将覆盖的对象；备份前确认备份目标与频率，恢复前先做一次新备份。" +
			"站点备份用 site.backups/site.backup.get/site.backup.create，恢复用 site.backup.restore（会覆盖当前站点）；" +
			"数据库备份用 database.backup（排队任务返回 job_id），恢复用 database.backup.restore；" +
			"日志轮转用 logs.lifecycle.get/write/run，面板自备份用 logs.panel_backups.list 与 logs.panel_backup.run。" +
			"任何删除/覆盖写（site.backup.restore/delete、database.backup.restore/delete、logs.lifecycle.write/run、logs.panel_backup.run）都必须逐次确认，执行前复述目标与回滚点。",
		Tools: []string{"site.backup*", "database.backup*", "logs.lifecycle*", "logs.panel_backup*"},
		Checklist: []string{
			"确认恢复点、对象与保留份数", "创建一次备份并校验归档/任务成功",
			"恢复前先做一次安全备份；覆盖写逐次确认", "演练恢复或列出回滚步骤",
			"删除/覆盖前复述目标与回滚点", "记录最近成功/失败时间",
		},
		OutputTemplate: "备份策略\n本次执行结果\n校验证据\n恢复步骤与风险",
	}
}
