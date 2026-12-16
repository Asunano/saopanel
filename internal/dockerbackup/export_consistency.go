package dockerbackup

// Export consistency: stop exactly one compose project before the bundle reads
// any project data, and start it again after the archive is published. The
// restart runs on a fresh context so a cancelled request cannot leave a stack
// down.

import (
	"context"
	"fmt"
	"time"
)

// dockerBackupRestartTimeout is independent of the export context: the project
// must come back even when the request that stopped it was cancelled after the
// agent had already stopped it.
const dockerBackupRestartTimeout = 10 * time.Minute

// exportConsistency is what the stop step learned. consistent is true when the
// project was quiescent for the whole read; wasRunning says whether a start is
// needed and which warning applies.
type exportConsistency struct {
	consistent bool
	wasRunning bool
}

// exportRestart is called from Export's defer. It may set the result error when
// the archive was published but the project could not be started again.
type exportRestart func(out *Result, err *error)

func noRestart(*Result, *error) {}

// quiesce performs the optional stop and returns the restart guard plus the
// manifest consistency facts. A stop failure aborts before any archive; a
// partial stop is rolled back with a best-effort start.
func (e *Exporter) quiesce(ctx context.Context, project string, stop bool) (
	exportRestart, exportConsistency, error) {
	if !stop {
		return noRestart, exportConsistency{}, nil
	}
	running, stopErr := e.Compose.StopProject(ctx, project)
	if stopErr != nil {
		if running {
			_ = e.restartProject(project)
		}
		return nil, exportConsistency{},
			coded(stopErr, "停止 Compose 项目失败，导出已中止")
	}
	consistency := exportConsistency{consistent: true, wasRunning: running}
	if !running {
		return noRestart, consistency, nil
	}
	return func(out *Result, err *error) {
		restartErr := e.restartProject(project)
		if restartErr == nil {
			return
		}
		if *err == nil {
			if out.Name != "" {
				*err = coded(restartErr, "备份已生成 "+out.Name+"，但项目重新启动失败")
			} else {
				*err = coded(restartErr, "导出失败，且项目重新启动失败")
			}
			return
		}
		*err = fmt.Errorf("%w；项目重新启动失败：%v", *err, restartErr)
	}, consistency, nil
}

func (e *Exporter) restartProject(project string) error {
	ctx, cancel := context.WithTimeout(context.Background(), dockerBackupRestartTimeout)
	defer cancel()
	return e.Compose.StartProject(ctx, project)
}
