package firewallrules

// P13-4 import apply. It re-validates the document, re-reads the host, writes
// rules, forwards and adopted system rules, records panel metadata, and rolls
// every new marker back if one write fails. A rollback of an adoption also
// re-inserts the original unmarked rule.

import (
	"context"
	"strings"
	"time"
)

// ApplyImport answers POST /v1/firewall/import.
func (m *Manager) ApplyImport(ctx context.Context, req ImportRequest) (ImportResult, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.opts.Host == nil {
		return ImportResult{}, coded(CodeUnavailable, "防火墙执行层未初始化")
	}
	plan, prepared, preparedFw, resolved, err := m.prepareApply(ctx, req)
	if err != nil {
		return ImportResult{}, err
	}
	result := ImportResult{
		SchemaVersion: SchemaVersion, Format: plan.format, Backend: plan.backend,
		Groups: []ImportGroupPreview{}, Skipped: plan.skipped,
		Warnings: plan.warnings, Persist: PersistResult{},
	}
	created, skipped, err := m.applyImportGroups(ctx, prepared, &result)
	if err != nil {
		return ImportResult{}, err
	}
	createdFw, skippedFw, err := m.applyImportForwards(ctx, preparedFw, &result)
	if err != nil {
		m.rollbackForwards(ctx, createdFw)
		m.rollbackImport(ctx, created)
		return ImportResult{}, err
	}
	adopted, err := m.applyAdoptions(ctx, resolved, &result)
	if err != nil {
		warnings := m.rollbackAdoptions(ctx, adopted)
		m.rollbackForwards(ctx, createdFw)
		m.rollbackImport(ctx, created)
		if len(warnings) > 0 {
			return ImportResult{}, codedf(CodeApplyFailed,
				"%s；回滚问题：%s", err.Error(), strings.Join(warnings, "; "))
		}
		return ImportResult{}, err
	}
	result.Summary = summarizeImport(plan, result.Groups)
	result.Summary.Created = len(created) + len(createdFw)
	result.Summary.Adopted = len(adopted)
	result.Summary.Skipped = skipped + skippedFw
	if len(created) == 0 && len(createdFw) == 0 && len(adopted) == 0 {
		return result, nil
	}
	backends := importBackends(prepared, preparedFw, adopted)
	var persistWarnings []string
	result.Persist, persistWarnings = m.persistImportedBackends(ctx, backends)
	result.Warnings = append(result.Warnings, persistWarnings...)
	result.Warnings = append(result.Warnings,
		persistNotSaved(result.Persist)...)
	return result, nil
}

// prepareApply validates the document, checks the host can serve it and
// resolves every adoption to an exact -S spec, all before the first write.
func (m *Manager) prepareApply(ctx context.Context, req ImportRequest) (*importPlan,
	[]preparedGroup, []preparedForward, []adoption, error) {
	plan, prepared, err := m.buildImport(req)
	if err != nil {
		return nil, nil, nil, nil, err
	}
	preparedFw := m.prepareForwards(plan)
	if plan.invalid > 0 || hasInvalidGroup(plan) {
		return nil, nil, nil, nil, coded(CodeImportInvalid,
			"导入文档包含无效行；请先预览并修正")
	}
	if len(prepared) == 0 && len(preparedFw) == 0 && len(plan.adoptions) == 0 {
		return nil, nil, nil, nil, coded(CodeImportInvalid, "没有可导入的受管规则")
	}
	if err := m.preflightImport(ctx, prepared); err != nil {
		return nil, nil, nil, nil, err
	}
	if err := m.preflightForwards(ctx, preparedFw); err != nil {
		return nil, nil, nil, nil, err
	}
	if err := m.preflightAdoptions(ctx, plan.adoptions); err != nil {
		return nil, nil, nil, nil, err
	}
	resolved, err := m.resolveAdoptions(ctx, plan.adoptions)
	if err != nil {
		return nil, nil, nil, nil, err
	}
	return plan, prepared, preparedFw, resolved, nil
}

// applyImportGroups writes one marker at a time and rolls back every marker it
// already created when a later write fails.
func (m *Manager) applyImportGroups(ctx context.Context, prepared []preparedGroup,
	result *ImportResult) ([]preparedGroup, int, error) {
	created, skipped := []preparedGroup{}, 0
	for _, group := range prepared {
		exists, err := m.markerExists(ctx, group.expansion, group.marker)
		if err != nil {
			m.rollbackImport(ctx, created)
			return nil, 0, err
		}
		if exists {
			preview := group.preview
			preview.Outcome, preview.Reason = "skip_exists", "主机已有相同 marker"
			result.Groups = append(result.Groups, preview)
			result.Warnings = append(result.Warnings, m.restoreSkippedMeta(group.marker,
				importGroupID(group), group.expansion.backend, preview)...)
			skipped++
			continue
		}
		warnings, err := m.writeRuleGroup(ctx, group.expansion, group.marker)
		result.Warnings = append(result.Warnings, warnings...)
		if err != nil {
			m.rollbackImport(ctx, created)
			return nil, 0, coded(CodeApplyFailed,
				"导入 "+group.marker+" 失败，已回滚本次新建规则："+err.Error())
		}
		preview := group.preview
		preview.Outcome = "created"
		result.Groups = append(result.Groups, preview)
		result.Warnings = append(result.Warnings,
			m.recordRuleMeta(group.marker, importGroupID(group), group.expansion.backend,
				preview.Note, importCreatedAt(preview))...)
		created = append(created, group)
	}
	return created, skipped, nil
}

// applyImportForwards writes each DNAT group and records its metadata.
func (m *Manager) applyImportForwards(ctx context.Context, prepared []preparedForward,
	result *ImportResult) ([]preparedForward, int, error) {
	created, skipped := []preparedForward{}, 0
	for _, forward := range prepared {
		exists, err := m.forwardMarkerExists(ctx, forward)
		if err != nil {
			return created, skipped, err
		}
		if exists {
			preview := forward.preview
			preview.Outcome, preview.Reason = "skip_exists", "主机已有相同 marker"
			result.Groups = append(result.Groups, preview)
			result.Warnings = append(result.Warnings, m.restoreSkippedMeta(forward.marker,
				forwardGroupID(forward), forward.backend, preview)...)
			skipped++
			continue
		}
		warnings, err := m.writeImportedForward(ctx, forward)
		result.Warnings = append(result.Warnings, warnings...)
		if err != nil {
			return created, skipped, coded(CodeApplyFailed,
				"导入转发 "+forward.marker+" 失败："+err.Error())
		}
		preview := forward.preview
		preview.Outcome = "created"
		result.Groups = append(result.Groups, preview)
		result.Warnings = append(result.Warnings,
			m.recordRuleMeta(forward.marker, forwardGroupID(forward), forward.backend,
				forward.req.Note, importCreatedAt(preview))...)
		created = append(created, forward)
	}
	return created, skipped, nil
}

// restoreSkippedMeta re-applies the document's metadata to a marker the host
// already owns, so an import also restores created_at/note after a lost panel
// metadata file. A document without metadata writes nothing.
func (m *Manager) restoreSkippedMeta(marker, groupID, backend string,
	preview ImportGroupPreview) []string {
	if preview.Note == "" && preview.CreatedAt == nil && preview.GroupID == "" {
		return nil
	}
	return m.recordRuleMeta(marker, groupID, backend, preview.Note,
		importCreatedAt(preview))
}

func (m *Manager) rollbackForwards(ctx context.Context, created []preparedForward) {
	for i := len(created) - 1; i >= 0; i-- {
		m.rollbackForward(ctx, created[i])
	}
}

// preflightImport refuses the whole document before the first write when a
// backend the document targets is not installed.
func (m *Manager) preflightImport(ctx context.Context, groups []preparedGroup) error {
	seen := map[string]bool{}
	for _, group := range groups {
		if group.expansion.useUFW {
			if seen["ufw"] {
				continue
			}
			seen["ufw"] = true
			if _, err := m.ensureUFW(ctx); err != nil {
				return err
			}
			continue
		}
		if group.expansion.useFirewalld {
			if seen["firewalld"] {
				continue
			}
			seen["firewalld"] = true
			if err := m.ensureFirewalld(ctx); err != nil {
				return err
			}
			continue
		}
		if group.expansion.useNFT {
			if seen["nftables"] {
				continue
			}
			seen["nftables"] = true
			if !m.hasBinary("nft") {
				return coded(CodeUnsupported, "主机没有安装 nftables（nft）")
			}
			continue
		}
		for _, binary := range binariesFor(group.expansion) {
			if seen[binary] {
				continue
			}
			seen[binary] = true
			if !m.hasBinary(binary) {
				return coded(CodeUnsupported, "主机没有安装 "+binary)
			}
		}
	}
	return nil
}

func (m *Manager) preflightForwards(ctx context.Context, forwards []preparedForward) error {
	seen := map[string]bool{}
	for _, forward := range forwards {
		binary := forward.backend
		if binary == "nftables" {
			binary = "nft"
		}
		if seen[binary] {
			continue
		}
		seen[binary] = true
		if !m.hasBinary(binary) {
			return coded(CodeUnsupported, "主机没有安装 "+binary)
		}
	}
	return nil
}

func (m *Manager) preflightAdoptions(ctx context.Context, candidates []adoptCandidate) error {
	seen := map[string]bool{}
	for _, cand := range candidates {
		if seen[cand.backend] {
			continue
		}
		seen[cand.backend] = true
		if !m.hasBinary(cand.backend) {
			return coded(CodeUnsupported, "主机没有安装 "+cand.backend)
		}
	}
	return nil
}

func (m *Manager) rollbackImport(ctx context.Context, created []preparedGroup) {
	for i := len(created) - 1; i >= 0; i-- {
		m.rollbackRule(ctx, created[i].expansion, created[i].marker)
	}
}

// importBackends is the deduplicated save list of everything the apply changed.
func importBackends(rules []preparedGroup, forwards []preparedForward,
	adopted []adoption) []string {
	seen := map[string]bool{}
	out := []string{}
	add := func(name string) {
		if name == "" || seen[name] {
			return
		}
		seen[name] = true
		out = append(out, name)
	}
	for _, group := range rules {
		for _, name := range persistenceBackends(group.expansion) {
			add(name)
		}
	}
	for _, forward := range forwards {
		add(forward.backend)
	}
	for _, item := range adopted {
		add(item.cand.backend)
	}
	return out
}

// persistImportedBackends saves each backend once after the whole document is
// written. Saved=false still means "live but not persisted".
func (m *Manager) persistImportedBackends(ctx context.Context,
	backends []string) (PersistResult, []string) {
	var merged PersistResult
	var warnings []string
	first := true
	for _, backend := range backends {
		res, warn := m.persist(ctx, backend)
		warnings = append(warnings, warn...)
		merged = mergePersist(merged, res, first)
		first = false
	}
	if merged.Attempted {
		m.recordPersist(strings.Join(backends, "+"), merged)
	}
	return merged, warnings
}

func persistNotSaved(result PersistResult) []string {
	if result.Attempted && !result.Saved {
		return []string{"导入规则已生效但未持久化；重启后可能丢失"}
	}
	return nil
}

// persistenceBackends names the save tool for one written expansion.
func persistenceBackends(e expansion) []string {
	switch {
	case e.useUFW:
		return []string{"ufw"}
	case e.useFirewalld:
		return []string{"firewalld"}
	case e.useNFT:
		return []string{"nftables"}
	}
	return binariesFor(e)
}

func forwardGroupID(forward preparedForward) string {
	if forward.preview.GroupID != "" {
		return forward.preview.GroupID
	}
	return forward.id
}

func importCreatedAt(preview ImportGroupPreview) time.Time {
	if preview.CreatedAt != nil {
		return preview.CreatedAt.UTC()
	}
	return time.Time{}
}

func importGroupID(group preparedGroup) string {
	if group.preview.GroupID != "" {
		return group.preview.GroupID
	}
	return group.id
}
