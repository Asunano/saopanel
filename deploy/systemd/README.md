# systemd units

`deploy/install.sh` is the source of truth for the unit content and the
resource ceilings in `06-安装与部署` §3.6. The two files here are reference
renders for review and manual install: `saopanel.service` and
`saopanel-agent.service`.

The installer always writes those two filenames with the standard systemd
resource ceilings. The memory profile (`standard` / `tiny`) is **not** selected
by an install flag or a separate unit: it is a panel setting
(`memory_profile: standard | tiny` in `panel.yaml`, editable under
`设置 → 面板 → 内存档位`). Saving the setting writes `memory_profile`; restart
the panel (`sp restart` or `systemctl restart saopanel`) to apply the profile to
the panel process, and connected node agents apply it on their next handshake
after reconnect. The systemd cgroup ceilings stay at the standard values.

Where the units live: the installer writes the real bodies into
`/opt/saopanel/units/` and leaves a symlink per unit in `/etc/systemd/system/`
(systemd only reads units it knows about). `systemctl status`/`journalctl` follow
the symlink, so a manual install is "copy into units/, link, daemon-reload", not
"copy into /etc/systemd/system" — `docs/design/path-model.md` §5 says why.

`scripts/gen-units.sh` renders both references through
`install.sh --print-unit panel|agent`, and `make units-check` compares the
committed references byte-for-byte with that render. Run `make units` after
changing a unit function in `install.sh`.

| File | MemoryHigh | MemoryMax | TasksMax |
|---|---|---|---|
| `saopanel.service` | 96M | 160M | 256 |
| `saopanel-agent.service` | — (unset) | — (unset) | — (unset) |

`LimitNOFILE=8192` is set on both units (01 §1.5). `CPUQuota=100%` pins one
core; `IOWeight=100` keeps a backup burst from starving the panel.
MemoryHigh is the throttle line, MemoryMax is the kill line: a runaway panel is
reclaimed before the kernel OOM-killer picks a random victim on a 1G box.

The agent unit deliberately carries **no** `MemoryHigh`, `MemoryMax` or
`TasksMax` (P9-4 / L-2). The administrator's terminal is a full root shell and
its processes are children in the agent's cgroup: the old 48M/96M ceilings
OOM-killed `apt upgrade`, compiles and `npm install` started from that shell.
They keep `CPUQuota=100%`, `IOWeight=100` and `LimitNOFILE=8192`; the agent's
own Go heap follows the profile the panel pushes in Welcome (`GOGC` /
`GOMEMLIMIT` via `profile.Apply`). Memory and process count are host-scale by
design — a root shell is allowed to consume host resources (plan 21 §1.1), so
size the host from its workload, not from the panel's profile. `make
units-check` fails if either half of this split drifts.

Neither unit sets `SAOPANEL_GOGC` / `SAOPANEL_GOMEMLIMIT` or `-tiny`: those
would override the panel-controlled profile. The profile supplies GOGC,
GOMEMLIMIT, GOMAXPROCS and, for the panel, sampling cadence and persistent
history (`profile.Panel(tiny)`), so the panel setting cannot drift from the
runtime numbers.

## Install

The manual form below is for an operator who installs the units without the
installer. The installer writes the same content to `saopanel.service` /
`saopanel-agent.service`; do not enable older profile-specific units alongside
them.

```bash
sudo install -m 0644 saopanel.service /etc/systemd/system/saopanel.service
sudo install -m 0644 saopanel-agent.service /etc/systemd/system/saopanel-agent.service
sudo systemctl daemon-reload
sudo systemctl enable --now saopanel.service saopanel-agent.service
```

## Verify

```bash
systemd-analyze verify /etc/systemd/system/saopanel.service
systemctl show saopanel.service -p MemoryHigh -p MemoryMax -p TasksMax -p LimitNOFILE
systemctl status saopanel.service --no-pager
```

`MemoryHigh`/`MemoryMax` require cgroup v2 (systemd ≥ 247). On a cgroup v1
host systemd still starts the unit but silently ignores the memory ceilings;
`systemd.unified_cgroup_hierarchy=1` is the fix.

## Log rotation

The panel rotates its own and site logs in-process (`log_lifecycle` in
`panel.yaml`), so a container needs no host timer. `install.sh` additionally
writes `/etc/logrotate.d/saopanel` when the `logrotate` package exists; that
file uses `copytruncate` because nginx/php-fpm may hold an open descriptor and
the unprivileged panel unit must not reload them. Verify it with:

```bash
sudo logrotate -d /etc/logrotate.d/saopanel
```
