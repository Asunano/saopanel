package exec

// Registration groups the tools by their namespace. The registry requires
// "<namespace>.<verb>" names owned by a matching provider, so the site tools are
// published under "site", the appstore ones under "appstore", and so on. The AI
// module calls Register from its own Register hook; the skills filter then decides
// which of them the model may see.

import (
	"fmt"
	"strings"

	"saopanel/internal/core/policy"
	"saopanel/internal/core/registry"
	"saopanel/pkg/tool"
)

// Register publishes every executable skill tool under its namespace.
func Register(reg *registry.Registry, tools []tool.Tool) error {
	if reg == nil {
		return fmt.Errorf("ai exec: registry is required")
	}
	grouped := map[string][]tool.Tool{}
	order := []string{}
	for _, t := range tools {
		owner, ok := namespaceOf(t.Name)
		if !ok {
			return fmt.Errorf("ai exec: tool %q has no namespace", t.Name)
		}
		if _, seen := grouped[owner]; !seen {
			order = append(order, owner)
		}
		grouped[owner] = append(grouped[owner], t)
	}
	for _, owner := range order {
		if err := reg.RegisterToolProviderWithResources(owner, resourcesFor(owner),
			grouped[owner]...); err != nil {
			return err
		}
	}
	return nil
}

// resourcesFor is the provider's reach declaration. Only the namespaces whose
// tools take filesystem paths declare the managed ring; a namespace such as
// docker or appstore takes ids, not paths, so declaring roots for it would tell
// the model (and the approval card) about a reach it does not have. The value
// mirrors policy.PlaceholderManaged: the live roots are whatever policy allows
// for the managed ring, never a hard-coded host path.
func resourcesFor(owner string) tool.Resources {
	switch owner {
	case "site", "files":
		return tool.Resources{Roots: []string{policy.PlaceholderManaged}}
	}
	return tool.Resources{}
}

// namespaceOf splits "<namespace>.<verb>".
func namespaceOf(name string) (string, bool) {
	i := strings.IndexByte(name, '.')
	if i <= 0 || i == len(name)-1 {
		return "", false
	}
	return name[:i], true
}
