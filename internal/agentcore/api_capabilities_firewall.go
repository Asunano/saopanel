package agentcore

import "saopanel/pkg/agentapi"

// firewallDomainCapability declares P13-1's inventory, P13-2's fixed-argv rule
// CRUD (UFW, iptables/ip6tables, firewalld policies and the nftables
// saopanel table) and P13-3/P13-4's operations: enable/disable, ping,
// persistence status, export/import, scan, sync and the management-backend
// selection.
func firewallDomainCapability() agentapi.DomainCapability {
	return agentapi.DomainCapability{
		Read:      true,
		Write:     true,
		Streaming: []string{},
		Features: []string{"inventory", "capabilities",
			"rules.add", "rules.delete", "rules.firewalld", "rules.nftables",
			"forwards.add", "forwards.delete", "forwards.nftables", "persist",
			"persist.status", "enable", "disable", "ping",
			"export", "import", "import.preview", "scan", "sync", "backend.switch",
			"takeover", "takeover.preview"},
		Approval: agentapi.ApprovalRequiredForWrite,
	}
}
