// Tool failures cross the wire as a plain result body: either
// "error <code>: <msg>" (invoke), "<code>: <msg>" (loop validation) or a JSON
// error envelope. The card should show a Chinese failure class first and keep
// the server's original code/message one level down, not paste a raw English
// string into the transcript.

export interface ToolFailure {
  code: string
  type: string
  message: string
  raw: string
}

const failureCopy: Record<string, { type: string; message: string }> = {
  args_invalid: {
    type: '参数错误',
    message: '工具参数缺失或格式不符合要求。',
  },
  outside_tool_roots: {
    type: '路径超出范围',
    message: '该路径不在模块允许访问的目录内。',
  },
  tool_roots_undeclared: {
    type: '未声明访问目录',
    message: '模块没有配置可访问目录，路径检查未通过。',
  },
  tool_not_allowed: {
    type: '工具不可用',
    message: '当前策略不允许调用这个工具。',
  },
  module_disabled: {
    type: '模块未启用',
    message: '该工具所属模块当前处于停用状态。',
  },
  database_admin_required: {
    type: '权限不足',
    message: '该操作需要管理员角色，当前身份无权执行。',
  },
  permission_denied: {
    type: '权限不足',
    message: '当前身份没有执行该操作的权限。',
  },
  forbidden: {
    type: '禁止访问',
    message: '服务器拒绝了这个工具请求。',
  },
  approval_args_too_large: {
    type: '参数过大',
    message: '参数超过审批允许的大小，操作没有执行。',
  },
  approval_expired: {
    type: '审批过期',
    message: '审批已过期，操作没有执行。',
  },
  approval_already_decided: {
    type: '重复审批',
    message: '这次审批已经处理过，不能重复执行。',
  },
  approval_session_lost: {
    type: '审批会话丢失',
    message: '审批记录还在，但原会话已经不可用。',
  },
  single_turn_tool_limit: {
    type: '调用额度用完',
    message: '本轮的这些工具调用已经达到上限。',
  },
  limit_request_denied: {
    type: '额度申请被拒',
    message: '本轮额外调用额度已经达到硬上限，不能继续增加。',
  },
  tool_call_id_missing: {
    type: '调用缺少标识',
    message: '工具调用缺少 call id，无法安全执行。',
  },
  session_tool_limit: {
    type: '会话额度用完',
    message: '当前会话累计的工具调用已经达到上限。',
  },
  session_budget_exhausted: {
    type: '会话额度用完',
    message: '本会话累计的工具调用已经达到服务端上限，新开一个对话可以继续。',
  },
  // Access modes (read / workspace / full). Each sentence says what the
  // operator can do next, because the fix is a click in the composer.
  mode_read_only: {
    type: '仅查看模式',
    message: '当前是「仅查看」模式，只能读取信息，写操作被拒绝。要修改，请在输入框把权限切到「站点与文件」或「完全权限」后重新发送。',
  },
  mode_workspace_denied: {
    type: '超出站点与文件范围',
    message: '「站点与文件」模式只能改站点根目录、站点配置和日志；装软件、改系统服务、SSH/防火墙、数据库需要切到「完全权限」。',
  },
  mode_destructive_denied: {
    type: '破坏性操作被模式拒绝',
    message: '当前模式不允许破坏性操作（删除、重置、清空等）。确需执行请切到「完全权限」，届时仍会逐次确认。',
  },
  conversation_conflict: {
    type: '对话已被更新',
    message: '该对话已被其他标签页修改，这次保存没有覆盖它；已重新读取最新内容，请确认后再操作。',
  },
  approval_nonce_not_accepted: {
    type: '审批未通过校验',
    message: '这次审批的随机串没有被接受（可能已过期或已被使用），操作没有执行；请重新发起这次操作。',
  },
  turn_timeout: {
    type: '执行超时',
    message: '本轮在时限内没有完成，已经返回的结果保留。',
  },
  internal: {
    type: '工具内部错误',
    message: '工具执行时发生了内部错误。',
  },
  not_found: {
    type: '目标不存在',
    message: '要访问的目标不存在或已经被移走。',
  },
  path_not_found: {
    type: '目标不存在',
    message: '目标路径不存在，可能已被移动或删除。',
  },
  dest_exists: {
    type: '目标已存在',
    message: '目标路径已存在：改名、移动、复制和回收站恢复都不会覆盖已有文件，请换一个新路径，或先处理旧目标。',
  },
  path_exists: {
    type: '路径已存在',
    message: '目标路径已经存在，这次创建没有执行。',
  },
  already_exists: {
    type: '目标已存在',
    message: '目标已经存在，本次没有覆盖它。',
  },
  confirm_required: {
    type: '缺少删除确认',
    message: '删除需要与目标同名确认，这次请求没有带确认，操作未执行。',
  },
  confirm_mismatch: {
    type: '删除确认不一致',
    message: '确认名与要删除的目标不一致，操作未执行。',
  },
  trash_not_found: {
    type: '回收站条目不存在',
    message: '回收站里找不到这个条目，可能已过期被清理或已经恢复过。',
  },
  policy_denied: {
    type: '路径被策略拒绝',
    message: '节点策略不允许改动这个路径。',
  },

  cmd_unavailable: {
    type: '命令执行不可用',
    message: '节点未启用可控命令执行或执行器不可用，这次命令没有执行；可改用 logs/system/net 等专用只读工具。',
  },
  cmd_not_allowed: {
    type: '命令不在白名单',
    message: '该二进制不在管理员配置的 ai.exec.allow 白名单内，或当前模式/审批不满足要求；cmd.run 只在完全权限并逐次确认后执行允许的绝对路径二进制，未执行任何命令。',
  },
  ping_unavailable: {
    type: 'Ping 不可用',
    message: '节点上没有可用的 ping 程序；改用 net.tcp_check 或 net.http_probe 验证连通性。',
  },
  net_target_blocked: {
    type: '目标地址被禁止',
    message: '目标指向云元数据地址（如 169.254.169.254），网络探测已拒绝；请改为业务可达的域名或 IP。',
  },
  system_unavailable: {
    type: '系统服务不可用',
    message: '节点的系统信息接口未接线或暂时不可用。',
  },
  systemd_unavailable: {
    type: 'systemd 不可用',
    message: '节点没有可用的 systemd（容器或非 systemd 主机），无法查看或操作系统服务单元。',
  },
  system_request_invalid: {
    type: '系统请求无效',
    message: '系统查询或操作参数不符合要求（如 limit/state/排序字段），请按返回信息修正后重试。',
  },
  system_unit_invalid: {
    type: '服务单元名无效',
    message: 'unit 必须是没有前后空白、带 .service 后缀的标准单元名。',
  },
  system_unit_protected: {
    type: '受保护的服务单元',
    message: '该单元属于系统关键服务或面板自身服务，节点拒绝停止/禁用；请在维护窗口人工处理。',
  },
  system_unit_confirm_invalid: {
    type: '服务确认不一致',
    message: '操作面板自身服务需要输入完整 unit 名作为确认，确认值不匹配，操作未执行。',
  },
  system_service_action_invalid: {
    type: '服务动作无效',
    message: '只支持 start/stop/restart 等允许的服务动作。',
  },
  system_service_failed: {
    type: '服务操作失败',
    message: '节点启停/重启该服务失败，请查看服务状态与日志后重试或人工处理。',
  },
  system_process_invalid: {
    type: '进程参数无效',
    message: 'PID 或进程查询参数不合法，请从 system.processes 重新获取 PID。',
  },
  system_process_not_found: {
    type: '进程不存在',
    message: '目标 PID 已退出或不存在，本次未发送终止信号。',
  },
  system_process_protected: {
    type: '受保护的进程',
    message: '不能结束 PID 1、面板自身或系统关键进程，节点已拒绝。',
  },
  system_process_confirm_invalid: {
    type: '进程确认不一致',
    message: '结束进程时 confirm 必须等于目标 PID，确认不匹配，操作未执行。',
  },
  system_timeout: {
    type: '系统操作超时',
    message: '节点在时限内没有返回系统信息/操作结果，状态可能未变，请重新读取确认。',
  },
  system_error: {
    type: '系统操作失败',
    message: '节点返回未归类的系统操作错误，请结合错误详情与节点日志排查。',
  },
  service_not_found: {
    type: '服务不存在',
    message: '节点上找不到这个 systemd 单元；先用 system.services 确认准确单元名。',
  },
  cron_unavailable: {
    type: '计划任务不可用',
    message: '节点计划任务存储/执行器暂不可用，任务未创建或未执行。',
  },
  cron_task_not_found: {
    type: '计划任务不存在',
    message: '找不到这个计划任务 id；先用 cron.list 重新确认。',
  },
  cron_conflict: {
    type: '计划任务版本冲突',
    message: '任务在读取后被修改（expected_version 过期）；先用 cron.get 重新读取 version 再提交。',
  },
  cron_busy: {
    type: '计划任务繁忙',
    message: '该任务有运行中的实例或节点正忙，稍后再试。',
  },
  cron_backend_unsupported: {
    type: '计划任务后端不支持',
    message: '只有 internal 后端支持在节点上直接执行；请切换任务后端或改由面板处理。',
  },
  firewall_confirm_invalid: {
    type: '防火墙确认不一致',
    message: '防火墙写操作需要输入工具要求的确切确认短语/目标标识（如 IMPORT FIREWALL RULES、TAKE OVER <target>、目标 id 或主机名），未执行。',
  },
  firewall_backend_unsupported: {
    type: '防火墙后端不支持',
    message: '当前系统不支持所选防火墙后端（仅支持 ufw/iptables/ip6tables/firewalld/nftables 等受管后端）。',
  },
  firewall_unavailable: {
    type: '防火墙不可用',
    message: '节点防火墙接口未接线或当前主机没有可用防火墙，操作未执行。',
  },
  firewall_ufw_missing: {
    type: 'UFW 未安装',
    message: '节点上找不到 ufw；请先安装或在界面切换后端。',
  },
  firewall_inactive: {
    type: '防火墙未启用',
    message: '防火墙当前未激活，无法执行依赖活动规则集的操作。',
  },
  firewall_rule_invalid: {
    type: '防火墙规则无效',
    message: '规则字段不合法，请按校验信息修正后重试。',
  },
  firewall_rule_exists: {
    type: '防火墙规则已存在',
    message: '已存在相同的受管规则，未重复添加。',
  },
  firewall_busy: {
    type: '防火墙操作进行中',
    message: '另一个防火墙变更尚未结束，稍后再试。',
  },
  firewall_change_not_found: {
    type: '防火墙变更不存在',
    message: '找不到对应的防火墙变更记录，可能已过期或被清理。',
  },
  firewall_change_not_undoable: {
    type: '防火墙变更不可撤销',
    message: '这次变更已超出可撤销阶段，请按当前状态重新预演。',
  },
  firewall_cancel_closed: {
    type: '防火墙取消失败',
    message: '变更已完成或关闭，无法再取消。',
  },
  firewall_plan_expired: {
    type: '防火墙预演已过期',
    message: '预演已过期，请重新预演并确认后再执行。',
  },
  firewall_apply_failed: {
    type: '防火墙应用失败',
    message: '应用规则失败；请检查节点防火墙状态与回滚结果。',
  },
  firewall_guard_failed: {
    type: '防火墙 SSH 守卫失败',
    message: 'SSH 端口守卫检查/保护失败，为避免断连变更未完成。',
  },
  firewall_rollback_failed: {
    type: '防火墙回滚失败',
    message: '应用失败后自动回滚也失败，请立即人工检查节点防火墙与 SSH 连通性。',
  },
  firewall_inspect_failed: {
    type: '防火墙检查失败',
    message: '读取当前防火墙状态失败，请确认后端与权限后重试。',
  },
  firewall_state_failed: {
    type: '防火墙状态异常',
    message: '无法确认防火墙运行状态，操作未执行。',
  },
  firewall_inventory_unavailable: {
    type: '防火墙清单不可用',
    message: '节点防火墙清单/接管预览暂不可用，请稍后重试。',
  },
  remote_backup_disabled: {
    type: '远端备份未启用',
    message: '远端备份在 panel.yaml 中被禁用；请由管理员在设置页启用后再试。',
  },
  remote_backup_unavailable: {
    type: '远端备份不可用',
    message: '远端备份配置不完整或存储未就绪，请管理员在设置页检查。',
  },
  remote_list_failed: {
    type: '远端对象列表失败',
    message: '列举远端备份对象失败，请检查端点、凭据、桶/路径与网络连通性。',
  },
  remote_backup_test_failed: {
    type: '远端备份测试失败',
    message: '探针上传/删除失败，请检查远端地址、凭据与网络后重试。',
  },
  settings_unavailable: {
    type: '面板设置不可用',
    message: '面板配置路径未接线或读取/保存设置失败。',
  },
  invalid_prefix: {
    type: '前缀无效',
    message: '远端对象前缀不合法，只允许 site/、database/、test/ 等受支持前缀。',
  },
  invalid_limit: {
    type: '数量限制无效',
    message: 'limit 必须在允许的范围内（1..200），请调整后重试。',
  },
  update_unavailable: {
    type: '更新检查不可用',
    message: '面板更新检查器未接线，暂时无法查询或检查更新。',
  },
  update_disabled: {
    type: '更新检查已关闭',
    message: '自动更新检查已禁用；请管理员在设置页开启后再检查。',
  },
  update_url_empty: {
    type: '更新源为空',
    message: 'update.url 未配置，无法检查更新；请管理员填写更新源地址。',
  },
  update_pubkey_missing: {
    type: '缺少更新公钥',
    message: '未固定发布公钥，无法验证签名更新；请管理员配置 update.pubkey。',
  },
  update_rate_limited: {
    type: '更新检查过于频繁',
    message: '距上次检查太近，请稍后再试。',
  },
  update_in_progress: {
    type: '更新检查进行中',
    message: '已有一次更新检查在运行，等它完成后再试。',
  },
  update_not_available: {
    type: '没有可用更新',
    message: '当前已是最新可用版本。',
  },
  update_request_failed: {
    type: '更新请求失败',
    message: '无法排队更新任务，请稍后重试或人工在界面操作。',
  },
  monitor_confirm_invalid: {
    type: '监控确认不一致',
    message: '删除告警规则/渠道时 confirm 必须等于目标名称，确认不匹配，操作未执行。',
  },
  monitor_webhook_failed: {
    type: '通知发送失败',
    message: 'Webhook 测试/发送失败，请检查 URL、证书与网络连通性。',
  },
  monitor_admin_required: {
    type: '监控操作需要管理员',
    message: '该监控操作需要管理员角色，当前身份无权执行。',
  },
  monitor_channel_invalid: {
    type: '通知渠道无效',
    message: '通知渠道配置不合法（类型/URL/字段校验失败），请修正后重试。',
  },
  monitor_channel_not_found: {
    type: '通知渠道不存在',
    message: '找不到这个通知渠道，可能已被删除；先用 monitor.channels 确认。',
  },
  monitor_rule_invalid: {
    type: '告警规则无效',
    message: '告警规则字段不合法，请按校验信息修正。',
  },
  monitor_rule_not_found: {
    type: '告警规则不存在',
    message: '找不到这条告警规则，可能已被删除。',
  },
  monitor_event_not_found: {
    type: '告警事件不存在',
    message: '找不到对应的告警事件，可能已被清理。',
  },
  monitor_request_invalid: {
    type: '监控请求无效',
    message: '监控查询/写入参数不符合要求，请修正后重试。',
  },
  monitor_unavailable: {
    type: '监控不可用',
    message: '监控存储未接线或暂时不可用。',
  },
  monitor_internal: {
    type: '监控内部错误',
    message: '监控模块处理时发生内部错误，请结合节点日志排查。',
  },
  database_unavailable: {
    type: '数据库服务不可用',
    message: '节点数据库管理接口暂不可用或未接线。',
  },
  database_server_not_found: {
    type: '数据库服务器不存在',
    message: '找不到这个已注册数据库服务器；先用 database.servers 确认 server_id。',
  },
  database_not_found: {
    type: '数据库不存在',
    message: '找不到这个数据库 id；先用 database.databases 确认。',
  },
  database_backup_not_found: {
    type: '数据库备份不存在',
    message: '找不到这个备份记录；先用 database.backups 确认 backup_id。',
  },
  database_backup_not_ready: {
    type: '数据库备份未就绪',
    message: '备份仍在生成/排队中或未完成，稍后重新读取状态。',
  },
  database_backup_archive_missing: {
    type: '备份归档缺失',
    message: '备份记录对应的归档文件不在节点上，无法恢复或下载。',
  },
  database_export_unsupported: {
    type: '数据库不支持导出',
    message: '该数据库引擎/实例不支持此导出操作。',
  },
  database_import_unsupported: {
    type: '数据库不支持导入',
    message: '该数据库引擎/实例不支持此导入操作。',
  },
  database_import_file_missing: {
    type: '导入文件缺失',
    message: '导入所需的文件在节点上不存在，请重新上传或选择文件。',
  },
  database_unsupported: {
    type: '数据库不支持该操作',
    message: '当前数据库引擎或服务器类型不支持这个操作。',
  },
  database_readonly: {
    type: '数据库只读',
    message: '数据库服务器或实例处于只读状态，无法执行写入。',
  },
  database_user_not_found: {
    type: '数据库账号不存在',
    message: '找不到这个数据库账号；先用 database.users 确认。',
  },
  database_user_exists: {
    type: '数据库账号已存在',
    message: '同名账号已经存在，未重复创建。',
  },
  database_user_protected: {
    type: '数据库账号受保护',
    message: '该账号是受保护的系统/管理账号，节点拒绝删除。',
  },
  database_error: {
    type: '数据库操作失败',
    message: '数据库执行返回错误，请结合错误详情与节点日志排查。',
  },
  database_binding_not_found: {
    type: '站点数据库绑定不存在',
    message: '找不到该站点与数据库的绑定关系，可能已解绑。',
  },
  database_secret_unavailable: {
    type: '数据库凭据不可用',
    message: '无法读取数据库凭据（未配置或密钥不可用），操作未执行。',
  },
  database_program_not_found: {
    type: '数据库程序不存在',
    message: '找不到该数据库实例对应的程序记录。',
  },
  database_program_not_managed: {
    type: '数据库程序未托管',
    message: '该数据库程序不由面板管理，无法通过 AI 工具操作。',
  },
  database_program_credential_refused: {
    type: '数据库凭据被拒绝',
    message: '节点拒绝使用该凭据或该凭据不安全，操作未执行。',
  },
  site_not_found: {
    type: '站点不存在',
    message: '找不到这个站点 id；先用 site.list 确认。',
  },
  sites_unavailable: {
    type: '站点服务不可用',
    message: '节点站点管理接口暂不可用或未接线。',
  },
  version_not_found: {
    type: '站点版本不存在',
    message: '找不到这个站点配置版本；先用 site.versions 确认。',
  },
  backup_not_found: {
    type: '站点备份不存在',
    message: '找不到这个站点备份；先用 site.backups 确认 backup_id。',
  },
  certificate_not_found: {
    type: '站点证书不存在',
    message: '该站点没有这份证书记录，先用 site.cert.get 确认。',
  },
  domain_required: {
    type: '缺少域名',
    message: '操作站点需要至少一个域名，请补充域名后重试。',
  },
  site_backup_database_failed: {
    type: '站点备份数据库失败',
    message: '站点打包时数据库转储失败，备份未完成；请检查数据库连接后重试。',
  },
  site_backup_database_missing: {
    type: '站点绑定数据库缺失',
    message: '站点绑定记录指向的数据库不存在，无法包含数据库备份。',
  },
  version_conflict: {
    type: '版本冲突',
    message: '对象在读取后已被修改（expected_version 过期）；请重新读取当前版本再提交。',
  },
  precondition_required: {
    type: '缺少版本前置条件',
    message: '写操作需要当前 version/etag（expected_version）生成前置条件，请先读取现状再重试。',
  },
  precondition_failed: {
    type: '前置条件不满足',
    message: '文件 etag/版本前置条件不匹配，可能已被其他操作修改；请重新读取后重试。',
  },
  path_denied: {
    type: '路径被拒绝访问',
    message: '节点策略不允许访问这个路径，操作未执行。',
  },
  extract_target_exists: {
    type: '解压目标已存在',
    message: '解压目标目录/文件已存在，未覆盖；请换目标或先处理旧文件。',
  },
  extract_invalid: {
    type: '压缩包无效',
    message: '无法识别或解压该压缩包，请确认格式与完整性。',
  },
  not_file: {
    type: '目标不是文件',
    message: '该日志读取操作要求目标是普通文件。',
  },
  log_source_not_found: {
    type: '日志源不存在',
    message: '找不到这个日志源；先用 logs.sources 确认 source 名称。',
  },
  lifecycle_unavailable: {
    type: '日志策略不可用',
    message: '日志生命周期存储未接线或暂时不可用。',
  },
  audit_unavailable: {
    type: '审计链不可用',
    message: '节点审计查询暂不可用，无法读取审计记录。',
  },
  backup_unavailable: {
    type: '备份服务不可用',
    message: '面板自备份存储/运行器未接线或暂不可用。',
  },
  backup_busy: {
    type: '备份正在进行',
    message: '已有备份/轮转任务在运行，稍后再试。',
  },
  redis_unavailable: {
    type: 'Redis 不可用',
    message: '节点本地 Redis 未运行或接口暂不可用。',
  },
  redis_key_invalid: {
    type: 'Redis key 无效',
    message: 'key 名称不合法（不能为空或包含 . / .. 段），请修正后重试。',
  },
  redis_key_not_found: {
    type: 'Redis key 不存在',
    message: '找不到这个 Redis key，可能已过期或被删除。',
  },
  redis_timeout: {
    type: 'Redis 操作超时',
    message: 'Redis 在时限内没有响应，请稍后重试。',
  },
  redis_unsupported: {
    type: 'Redis 不支持该操作',
    message: '当前 Redis 版本或配置不支持该只读操作。',
  },
  redis_cli_missing: {
    type: 'redis-cli 缺失',
    message: '节点上找不到 redis-cli，无法采集 Redis 信息。',
  },
  redis_auth_failed: {
    type: 'Redis 认证失败',
    message: 'Redis 密码/认证配置不正确，无法读取数据。',
  },
}

function copyFor(code: string): { type: string; message: string } {
  return failureCopy[code] ?? {
    type: '工具执行失败',
    message: code ? `工具返回错误（${code}）。` : '工具没有返回可识别的错误类型。',
  }
}

/** The Chinese copy for a known code, or null. Used where a server error code
 * (a banner, not a tool result) must reuse the same wording as the cards. */
export function failureCopyFor(code: string): { type: string; message: string } | null {
  return failureCopy[code] ?? null
}

function fromEnvelope(text: string): { code: string; message: string } | null {
  if (!text.trim().startsWith('{')) return null
  try {
    const value = JSON.parse(text) as Record<string, unknown>
    const error = value.error
    const nested = error && typeof error === 'object' && !Array.isArray(error)
      ? (error as Record<string, unknown>)
      : null
    const code = String(
      (typeof error === 'string' ? error : '') || nested?.code || value.code || '',
    ).trim()
    if (!code) return null
    const message = String(
      nested?.message || nested?.msg || value.message || value.msg || '',
    ).trim()
    return { code, message }
  } catch {
    return null
  }
}

export function parseToolFailure(result: string | undefined): ToolFailure {
  const raw = (result ?? '').trim()
  const envelope = fromEnvelope(raw)
  if (envelope) {
    return { code: envelope.code, raw, ...copyFor(envelope.code) }
  }
  const match = raw.match(/^(?:error\s+)?([a-z][a-z0-9_]*)\s*:\s*([\s\S]*)$/i)
  if (match) {
    const code = match[1].toLowerCase()
    return { code, raw, ...copyFor(code) }
  }
  if (/denied|rejected/i.test(raw) && /user|approval/i.test(raw)) {
    return {
      code: 'denied',
      type: '已拒绝',
      message: '你拒绝了这次操作，工具没有执行。',
      raw,
    }
  }
  return {
    code: '',
    type: '工具执行失败',
    message: raw && /[\u4e00-\u9fff]/.test(raw) ? raw : '工具没有返回可识别的错误信息。',
    raw,
  }
}
