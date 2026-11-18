# systemd units

These four files are the source of truth for the resource ceilings in
`06-安装与部署` §3.6. The installer (M0-6) copies exactly one panel unit and one
agent unit; nothing is generated at install time.

| File | Profile | GOGC / GOMEMLIMIT | MemoryHigh | MemoryMax |
|---|---|---|---|---|
| `saopanel.service` | standard | 50 / 64MiB | 96M | 160M |
| `saopanel-tiny.service` | tiny | 25 / 48MiB | 48M | 96M |
| `saopanel-agent.service` | standard | 40 / 32MiB | 48M | 96M |
| `saopanel-agent-tiny.service` | tiny | 25 / 20MiB | 32M | 64M |

All four set `TasksMax=256` and `LimitNOFILE=8192` (01 §1.5). `CPUQuota=100%`
pins one core; `IOWeight=100` keeps a backup burst from starving the panel.
MemoryHigh is the throttle line, MemoryMax is the kill line: a runaway panel is
reclaimed before the kernel OOM-killer picks a random victim on a 1G box.

`-tiny` is not just an env-var shortcut. It also selects 60s sampling and
disables persistent metric history (`profile.Panel(true)`), so the unit and the
flag cannot drift.

## Install

```bash
sudo install -m 0644 saopanel-tiny.service /etc/systemd/system/saopanel.service
sudo install -m 0644 saopanel-agent-tiny.service /etc/systemd/system/saopanel-agent.service
sudo systemctl daemon-reload
sudo systemctl enable --now saopanel.service saopanel-agent.service
```

Use the non-tiny files on a box with ≥2GB RAM. Never enable both panel units:
they bind the same port.

## Verify

```bash
systemd-analyze verify /etc/systemd/system/saopanel.service
systemctl show saopanel.service -p MemoryHigh -p MemoryMax -p TasksMax -p LimitNOFILE
systemctl status saopanel.service --no-pager
```

`MemoryHigh`/`MemoryMax` require cgroup v2 (systemd ≥ 247). On a cgroup v1
host systemd still starts the unit but silently ignores the memory ceilings;
`systemd.unified_cgroup_hierarchy=1` is the fix.
