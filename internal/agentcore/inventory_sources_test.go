package agentcore

import (
	"testing"

	"saopanel/pkg/protocol"
)

// TestInventoryHostCarriesCPUState keeps the inventory summary from flattening
// a warming-up or estimated CPU into a confident 0%. The dashboard branches on
// these two flags to decide between "—" and a last-known value.
func TestInventoryHostCarriesCPUState(t *testing.T) {
	estimated := inventoryHost(protocol.Snapshot{CPU: protocol.CPU{
		Model: "Test CPU", Cores: 2, UsagePct: 37.5, Estimated: true,
	}})
	if estimated.CPU.UsagePct != 37.5 || estimated.CPU.WarmingUp || !estimated.CPU.Estimated {
		t.Fatalf("estimated host cpu = %+v", estimated.CPU)
	}

	warming := inventoryHost(protocol.Snapshot{CPU: protocol.CPU{
		Model: "Test CPU", Cores: 2, WarmingUp: true,
	}})
	if !warming.CPU.WarmingUp || warming.CPU.Estimated || warming.CPU.UsagePct != 0 {
		t.Fatalf("warming host cpu = %+v", warming.CPU)
	}
}
