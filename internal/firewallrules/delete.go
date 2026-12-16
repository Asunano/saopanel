package firewallrules

// The per-backend delete scan. manager.go owns the locked orchestration and the
// result shape; this file owns the backend walks so each stays inside the
// function budget and a new backend has one place to add.

import (
	"context"
	"strings"
)

func (m *Manager) deleteLegacy(ctx context.Context, marker string, scanRules bool,
	chains []iptablesChain) (int, []string, []string, error) {
	deleted := 0
	var warnings []string
	backends := make([]string, 0, 3)
	if scanRules && m.hasBinary("ufw") {
		n, warn, err := m.deleteUFW(ctx, marker)
		warnings = append(warnings, warn...)
		if err != nil {
			return deleted, backends, warnings, err
		}
		if n > 0 {
			deleted += n
			backends = append(backends, "ufw")
		}
	}
	for _, binary := range []string{"iptables", "ip6tables"} {
		n, warn, err := m.deleteIPTables(ctx, binary, marker, chains)
		warnings = append(warnings, warn...)
		if err != nil {
			return deleted, backends, warnings, err
		}
		if n > 0 {
			deleted += n
			backends = append(backends, binary)
		}
	}
	return deleted, backends, warnings, nil
}

func (m *Manager) deleteNative(ctx context.Context, id, marker string, scanRules bool) (int, []string, []string, error) {
	deleted := 0
	var warnings []string
	backends := make([]string, 0, 2)
	if scanRules && m.hasBinary("firewall-cmd") {
		n, warn, err := m.deleteFirewalld(ctx, id)
		warnings = append(warnings, warn...)
		if err != nil {
			return deleted, backends, warnings, err
		}
		if n > 0 {
			deleted += n
			backends = append(backends, "firewalld")
		}
	}
	nftChains := nftFilterChains()
	if !scanRules {
		nftChains = nftForwardChains()
	}
	n, warn, err := m.deleteNFT(ctx, marker, nftChains)
	warnings = append(warnings, warn...)
	if err != nil {
		return deleted, backends, warnings, err
	}
	if n > 0 {
		deleted += n
		backends = append(backends, "nftables")
	}
	return deleted, backends, warnings, nil
}

func (m *Manager) persistDeleted(ctx context.Context, backends []string) (PersistResult, []string) {
	var warnings []string
	var persist PersistResult
	first := true
	for _, backend := range backends {
		res, warn := m.persist(ctx, backend)
		warnings = append(warnings, warn...)
		persist = mergePersist(persist, res, first)
		first = false
	}
	if persist.Attempted {
		m.recordPersist(strings.Join(backends, "+"), persist)
	}
	return persist, warnings
}
