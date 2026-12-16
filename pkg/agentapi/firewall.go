package agentapi

// DomainFirewall is the read-only P13-1 host firewall inventory. It is a
// separate domain from security because /v1/firewall/inventory answers
// "what is on this host" even when no writable backend exists, while security
// owns the ufw write workflow.
const DomainFirewall = "firewall"
