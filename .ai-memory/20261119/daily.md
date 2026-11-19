# 工作日志 - 2026-11-19

> 21:00 复盘时回填（当天未启用项目记忆，条目按 commit 与会话证据重建；append-only 从本节起生效）。
> session-id: 20261119-1053

## [10:53] 会话开始: 用户先要"用户画像"，随即改口"代码编程"，跳过画像 → 转入 saopanel 项目开发
## [11:12] 动作: M1-B 写入管线 + 快照回滚 + 审批门 + file/logs 模块
- 文件: cmd/saopanel、internal/core/{pipeline,approval,snapshot}、internal/modules/{file,logs}
- 验证: commit bfbcf25
## [12:12-16:26] 动作: M1-C 工具根/清单投影/AI 对话/审批流（多次提交）
- 关键决策: AI 不得阻塞启动（c90220e）；工具根在调用时展开并在 invoke 侧强制（55fcea8）
- 验证: commit 536c383 / 55fcea8 / ab8ced6 / dd5d2d1 / c90220e / a9e5998 / 12e2ff6
## [17:51-18:40] 动作: M2-A 应用商店：manifest 校验 + 静态 nginx 包 + 托管安装；M2-A2 权限与真 job
- 文件: internal/appstore/{manifest,state}、internal/jobs/{appinstall,process}、web/src/views/appstore
- 验证: commit b6955f5 / 61398e9
## [20:11-20:31] 动作: 特权操作交给 agent；unit 权限真正撤掉
- 结论: units-check 之前两边同错（ERR-001），a671110 改成双向断言并验证
- 验证: commit 6b2a8e1 / 0d979e1 / a671110；make units-check 绿
## [20:30-21:00] 动作: 真机（23.94.128.9）部署验收，ssh 认证阶段被对端断开
- 结论: 用 ControlMaster 复用通道绕过后连通；根因未证实（ERR-004）
- 未完成: 容器构建与真机安装验收未跑完（见 handoff.md）
