// Read-only prompts only. The buttons fill the standard textarea; they never
// submit, so a mis-tap cannot turn into an unapproved tool call.
export const shortcutPrompts = [
  {
    label: '服务器巡检',
    hint: 'CPU、内存、磁盘与关键服务',
    prompt: '巡检这台服务器，检查 CPU、内存、磁盘、负载和关键服务状态。先只读检查，给出结论和需要处理的项。',
  },
  {
    label: '查最近日志',
    hint: 'panel 与 agent 的最近报错',
    prompt: '查看 panel 和 agent 最近 20 行日志，指出异常或报错；只读，不要重启服务。',
  },
  {
    label: '磁盘 / 内存',
    hint: '找出占用最高的目录和进程',
    prompt: '检查磁盘使用率和内存占用，找出占用最高的目录和进程；只读。',
  },
  {
    label: '站点状态',
    hint: '站点运行状态与最近错误',
    prompt: '检查已配置站点的运行状态和最近错误日志，告诉我哪些站点异常；只读。',
  },
]
