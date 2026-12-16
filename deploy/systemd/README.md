# systemd units

`deploy/install.sh` is the source of truth for the unit content and the
resource ceilings in `06-安装与部署` §3.6. These four files are reference
renders for review and manual install: two filenames × two profiles.

The installer writes exactly two filenames, `saopanel.service` and
`saopanel-agent.service`. `--tiny` changes their content; it does not select a
second filename. The `-tiny` reference files therefore carry the tiny render
for the same two units.

Where the units live: the installer writes the real bodies into
`/opt/saopanel/units/` and leaves a symlink per unit in `/etc/systemd/system/`
(systemd only reads units it knows about). `systemctl status`/`journalctl` follow
the symlink, so a manual install is "copy into units/, link, daemon-reload", not
"copy into /etc/systemd/system" — `docs/design/path-model.md` §5 says why.

`scripts/gen-units.sh` renders all four references through
`install.sh --print-unit panel|agent [--tiny]`, and `make units-check` compares
the committed references byte-for-byte with that render. Run `make units` after
changing a unit function in `install.sh`.

| File | Profile | GOGC / GOMEMLIMIT | MemoryHigh | MemoryMax |
|---|---|---|---|---|
| `saopanel.service` | standard | 50 / 64MiB | 96M | 160M |
| `saopanel-tiny.service` | tiny | 25 / 48MiB | 48M | 96M |
| `saopanel-agent.service` | standard | 40 / 32MiB | — (unset) | — (unset) |
| `saopanel-agent-tiny.service` | tiny | 25 / 20MiB | — (unset) | — (unset) |

The two panel units set `TasksMax=256`; all four set `LimitNOFILE=8192`
(01 §1.5). `CPUQuota=100%` pins one core; `IOWeight=100` keeps a backup burst
from starving the panel.
MemoryHigh is the throttle line, MemoryMax is the kill line: a runaway panel is
reclaimed before the kernel OOM-killer picks a random victim on a 1G box.

The agent units deliberately carry **no** `MemoryHigh`, `MemoryMax` or
`TasksMax` (P9-4 / L-2). The administrator's terminal is a full root shell and
its processes are children in the agent's cgroup: the old 48M/96M (tiny
32M/64M) ceilings OOM-killed `apt upgrade`, compiles and `npm install` started
from that shell. They keep `CPUQuota=100%`, `IOWeight=100` and
`LimitNOFILE=8192`; the agent's own Go heap is still bounded by
`SAOPANEL_GOMEMLIMIT`. Memory and process count are host-scale by design — a
root shell is allowed to consume host resources (plan 21 §1.1), so size the
host from its workload, not from the panel's tiny profile. `make units-check`
fails if either half of this split drifts.

`-tiny` is not just an env-var shortcut. It also selects 60s sampling and
disables persistent metric history (`profile.Panel(true)`), so the unit and the
flag cannot drift.

## Install

The manual form below is for an operator who installs the units without the
installer. The installer writes the same content to `saopanel.service` /
`saopanel-agent.service`; do not enable both a standard and a tiny panel unit.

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

## Log rotation

The panel rotates its own and site logs in-process (`log_lifecycle` in
`panel.yaml`), so a container needs no host timer. `install.sh` additionally
writes `/etc/logrotate.d/saopanel` when the `logrotate` package exists; that
file uses `copytruncate` because nginx/php-fpm may hold an open descriptor and
the unprivileged panel unit must not reload them. Verify it with:

```bash
sudo logrotate -d /etc/logrotate.d/saopanel
```
