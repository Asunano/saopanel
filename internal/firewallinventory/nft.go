package firewallinventory

import (
	"encoding/json"
	"fmt"
	"strings"
)

type nftDoc struct {
	Nftables []map[string]json.RawMessage `json:"nftables"`
}

type nftTable struct {
	Family string `json:"family"`
	Name   string `json:"name"`
	Handle int    `json:"handle"`
}

type nftChain struct {
	Family string `json:"family"`
	Table  string `json:"table"`
	Name   string `json:"name"`
	Type   string `json:"type"`
	Hook   string `json:"hook"`
	Policy string `json:"policy"`
	Handle int    `json:"handle"`
}

type nftRuleRow struct {
	Family  string            `json:"family"`
	Table   string            `json:"table"`
	Chain   string            `json:"chain"`
	Handle  int               `json:"handle"`
	Comment string            `json:"comment"`
	Expr    []json.RawMessage `json:"expr"`
}

type nftParse struct {
	defaults     []Default
	rules        []Rule
	forwards     []Forward
	managedTable bool
}

func parseNFTRuleset(raw []byte) (nftParse, error) {
	var doc nftDoc
	if err := json.Unmarshal(raw, &doc); err != nil {
		return nftParse{}, err
	}
	chains := map[string]nftChain{}
	tables := map[string]nftTable{}
	var rows []nftRuleRow
	for _, entry := range doc.Nftables {
		if value, ok := entry["table"]; ok {
			var table nftTable
			if json.Unmarshal(value, &table) == nil {
				tables[tableKey(table.Family, table.Name)] = table
			}
		}
		if value, ok := entry["chain"]; ok {
			var chain nftChain
			if json.Unmarshal(value, &chain) == nil {
				chains[chainKey(chain.Family, chain.Table, chain.Name)] = chain
			}
		}
		if value, ok := entry["rule"]; ok {
			var row nftRuleRow
			if json.Unmarshal(value, &row) == nil {
				rows = append(rows, row)
			}
		}
	}
	out := nftParse{}
	for _, table := range tables {
		if managedNFTTable(table) {
			out.managedTable = true
		}
	}
	for _, chain := range chains {
		if policy := strings.TrimSpace(chain.Policy); policy != "" {
			out.defaults = append(out.defaults, Default{
				Backend: "nftables", Family: chain.Family, Table: chain.Table,
				Chain: chain.Name, Policy: strings.ToLower(policy),
			})
		}
	}
	for _, row := range rows {
		chain := chains[chainKey(row.Family, row.Table, row.Chain)]
		rule, forward, ok := parseNFTRule(row, chain)
		if !ok {
			continue
		}
		out.rules = append(out.rules, rule)
		if forward != nil {
			out.forwards = append(out.forwards, *forward)
		}
	}
	return out, nil
}

func tableKey(family, name string) string { return family + ":" + name }
func chainKey(family, table, name string) string {
	return family + ":" + table + ":" + name
}

// managedNFTTable distinguishes a native nft table from the compatibility view
// of iptables-nft. iptables-nft publishes standard ip/ip6 tables (filter, nat,
// mangle, raw, security); a native configuration usually uses inet or a
// non-standard name. firewalld and Docker tables are accounted for by their own
// backends and must not manufacture a conflict here.
func managedNFTTable(table nftTable) bool {
	name := strings.ToLower(table.Name)
	if name == "" || strings.Contains(name, "firewalld") || strings.Contains(name, "docker") {
		return false
	}
	if table.Family == "inet" {
		return true
	}
	switch name {
	case "filter", "nat", "mangle", "raw", "security":
		return false
	}
	return table.Family == "ip" || table.Family == "ip6"
}

func parseNFTRule(row nftRuleRow, chain nftChain) (Rule, *Forward, bool) {
	rule := Rule{
		Ref:     fmt.Sprintf("nft:%s:%s:%s:%d", row.Family, row.Table, row.Chain, row.Handle),
		Backend: "nftables", Family: row.Family, Table: row.Table, Chain: row.Chain,
		Direction: nftDirection(chain, row.Chain), Action: "unknown",
		Protocol: "all", Source: "any", Destination: "any",
		Comment: row.Comment, Marker: markerOf(row.Comment),
		Docker: strings.Contains(strings.ToLower(row.Table+row.Chain), "docker"),
		Raw:    nftRaw(row),
	}
	rule.Managed = rule.Marker != ""
	var dnat *Forward
	for _, expr := range row.Expr {
		action, forward := nftExpression(&rule, expr)
		if action != "" {
			rule.Action = action
		}
		if forward != nil {
			dnat = forward
		}
	}
	if rule.Ports == "" {
		rule.Ports = "any"
	}
	if dnat != nil {
		dnat.Ref, dnat.Backend, dnat.Family = rule.Ref, rule.Backend, rule.Family
		dnat.Table, dnat.Chain, dnat.Protocol = rule.Table, rule.Chain, rule.Protocol
		dnat.Source, dnat.Comment, dnat.Managed, dnat.Docker = rule.Source, rule.Comment, rule.Managed, rule.Docker
		dnat.PublicPort, dnat.Raw = rule.Ports, rule.Raw
	}
	return rule, dnat, true
}

func nftDirection(chain nftChain, name string) string {
	switch strings.ToLower(chain.Hook) {
	case "input":
		return "in"
	case "output":
		return "out"
	case "forward":
		return "forward"
	}
	switch strings.ToUpper(name) {
	case "INPUT":
		return "in"
	case "OUTPUT":
		return "out"
	case "FORWARD":
		return "forward"
	}
	return "unknown"
}

func nftRaw(row nftRuleRow) string {
	raw, err := json.Marshal(row)
	if err != nil {
		return ""
	}
	return string(raw)
}
