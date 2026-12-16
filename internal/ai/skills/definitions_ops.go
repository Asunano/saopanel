package skills

// The P0/P1 operations scenarios added with the logs/system/cron/net/redis,
// panel and command surfaces. Each owns its own namespace (system and cron
// overlap diagnose for read evidence, panel overlaps diagnose on two read
// tools, and system.* overlaps host): Filter keeps an overlapping tool visible
// while any owning skill is enabled, and hides it only when all owners are off.

func opsSkills() []Skill {
	return []Skill{hostSkill(), panelSkill(), cmdSkill()}
}

func hostSkill() Skill {
	return Skill{
		ID: "host", Title: "主机运维", Enabled: true,
		Description: "查看主机清单/服务/进程，启停 systemd 服务、结束进程，创建与管理计划任务。",
		SystemPrompt: "改服务、杀进程或建/改计划任务前先用 system.inventory/services/service.get/processes 与 cron.list/cron.get 读取现状与 version；" +
			"受保护的 systemd 单元、面板自身服务与受保护进程（如 PID 1）会被节点拒绝，不要尝试绕过。" +
			"cron.update/cron.delete/cron.enable/cron.disable 必须带 expected_version（取自 cron.get 的 version，省略会返回 428），" +
			"cron.create 在 run_as=root 时 confirm 必须等于 name；" +
			"启停/重启服务、结束进程、删除/停用任务等高风险操作逐次确认并复述影响，失败时如实报告错误码与原因。",
		Tools: []string{"system.*", "cron.*"},
		Checklist: []string{
			"先用 system.inventory/services/service.get/processes 或 cron.list/cron.get 读取现状与版本",
			"确认目标不在受保护单元/进程清单内，不操作系统关键单元",
			"cron 修改前带 expected_version；run_as=root 带 confirm=name",
			"高风险写操作逐次确认并复述影响",
			"执行后重新读取状态/运行历史（cron.runs）验证",
		},
		OutputTemplate: "目标（unit/pid/task）与现状\n执行动作与结果\n验证（状态/运行历史）\n失败原因与回滚建议",
	}
}

func panelSkill() Skill {
	return Skill{
		ID: "panel", Title: "面板运维", Enabled: true,
		Description: "只读查看远端备份配置/对象、测试远端备份连通性，查看更新状态与检查更新；不修改 panel.yaml 或执行更新。",
		SystemPrompt: "面板状态只读查询：用 panel.backup_remote.status/objects 查看远端备份配置（凭据只显示已配置标记）与对象列表，" +
			"用 panel.update.status/panel.update.check 查看版本与检查更新（只拉取签名版本信息，不改本地，30 秒超时）；" +
			"panel.backup_remote.test 会上传并删除探针对象，属于写操作需审批，执行前说明会读写远端备份存储。" +
			"更新应用、panel.yaml 编辑与面板恢复由管理员在设置页人工操作，不要声称可以代办。",
		Tools: []string{"panel.*"},
		Checklist: []string{
			"只用 panel.backup_remote.status/objects 与 panel.update.status/check 读取状态",
			"panel.backup_remote.test 前说明会读写远端备份存储并等待审批",
			"报告返回的版本/对象/错误，不修改 panel.yaml",
			"更新应用与面板恢复提示由管理员在界面操作",
		},
		OutputTemplate: "查询目标（远端备份/更新）\n返回状态与对象/版本\n连通性或检查结果\n人工操作建议",
	}
}

func cmdSkill() Skill {
	return Skill{
		ID: "cmd", Title: "命令执行", Enabled: true,
		Description: "在节点上执行固定只读诊断命令，或经管理员白名单与逐次审批执行允许的二进制。",
		SystemPrompt: "优先用 cmd.diag（只读、固定命令表，如 uptime/df/free/ip_addr/ps_top/systemctl_status/journalctl_unit），只读模式也可用；" +
			"cmd.run 仅在管理员白名单内的绝对路径二进制可用，需要完全权限与逐次审批，不进计划授权；" +
			"无白名单配置或非白名单目标会被拒绝，不要尝试用参数拼 shell 或绕过白名单。" +
			"如实报告实际执行的命令与参数、退出码和错误；输出被截断时必须说明截断。",
		Tools: []string{"cmd.*"},
		Checklist: []string{
			"能用 cmd.diag 满足时不用 cmd.run",
			"确认命令在管理员白名单内且为绝对路径、无 shell 拼接",
			"cmd.run 需完全权限并逐次确认",
			"报告命令、参数、退出码与输出（标注截断）",
		},
		OutputTemplate: "命令与参数\n退出码与结果摘要\n输出证据（截断说明）\n失败原因与后续建议",
	}
}
