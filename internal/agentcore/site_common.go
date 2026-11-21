package agentcore

// 00-common.conf is the one file in site-conf that does not belong to a single
// site: proxy sites share the WebSocket upgrade map. The agent derives it from
// the files that are actually present, so an apply, delete or archive cannot
// leave a stale map behind or remove one a proxy still needs.

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"

	"saopanel/internal/site"
)

const proxyCommonFile = "00-common.conf"

// proxyMarker is the variable the shared map defines. A site file that refers
// to it cannot pass nginx -t unless 00-common.conf is present.
const proxyMarker = "$connection_upgrade"

// syncProxyCommon writes the shared map when at least one site needs it, and
// removes it when none does. Callers hold SiteManager.fileMu.
func (m *SiteManager) syncProxyCommon() error {
	path := filepath.Join(m.opts.ConfDir, proxyCommonFile)
	needs, err := hasProxySite(m.opts.ConfDir)
	if err != nil {
		return err
	}
	if !needs {
		if err := os.Remove(path); err != nil && !os.IsNotExist(err) {
			return err
		}
		return nil
	}
	cur, err := os.ReadFile(path)
	if err == nil && bytes.Equal(cur, []byte(site.ProxyCommonConf)) {
		return nil
	}
	if err != nil && !os.IsNotExist(err) {
		return err
	}
	return writeAtomic(path, []byte(site.ProxyCommonConf), 0o644)
}

// hasProxySite scans the site files, excluding 00-common.conf itself.
func hasProxySite(dir string) (bool, error) {
	entries, err := os.ReadDir(dir)
	if os.IsNotExist(err) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	for _, entry := range entries {
		name := entry.Name()
		if entry.IsDir() || name == proxyCommonFile || !strings.HasSuffix(name, ".conf") {
			continue
		}
		data, err := os.ReadFile(filepath.Join(dir, name))
		if err != nil {
			if os.IsNotExist(err) {
				continue
			}
			return false, err
		}
		if bytes.Contains(data, []byte(proxyMarker)) {
			return true, nil
		}
	}
	return false, nil
}

// syncProxyCommonAfterRollback restores the shared map if restoring a site file
// made a proxy appear again. A failed -t must not leave the rollback without the
// map it needs.
func (m *SiteManager) syncProxyCommonAfterRollback() {
	if err := m.syncProxyCommon(); err != nil {
		m.log.Error("site.proxy_common.rollback", "err", err)
	}
}

// rollbackApply restores a site file when the shared map could not be updated,
// and leaves the result in the same vocabulary as a write failure.
func (m *SiteManager) rollbackApply(path string, old []byte, existed bool, backup string, cause error) SiteApplyResult {
	res := SiteApplyResult{
		Code:       "write_failed",
		Msg:        "sync " + proxyCommonFile + ": " + cause.Error(),
		ConfigPath: path,
		Snapshot:   backup,
	}
	if m.restore(path, old, existed) {
		res.Restored = true
		m.syncProxyCommonAfterRollback()
	}
	return res
}
