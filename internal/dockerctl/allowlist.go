package dockerctl

import "strings"

// ContainerAllowed applies the deployment's docker.allowed_containers policy to
// one resolved container name. An entry is either an exact name or a prefix
// ending in "*"; allow_all bypasses the list, an empty list and an empty name
// allow nothing.
//
// The docker module and the panel's BFF share this one function: the container
// writes, the terminal ticket and the socket-time re-check must agree on what a
// managed container is, and one grammar cannot drift from itself.
func ContainerAllowed(allowAll bool, allowed []string, name string) bool {
	if allowAll {
		return true
	}
	name = strings.TrimPrefix(strings.TrimSpace(name), "/")
	if name == "" {
		return false
	}
	for _, entry := range allowed {
		entry = strings.TrimSpace(entry)
		switch {
		case entry == "":
			continue
		case strings.HasSuffix(entry, "*"):
			if strings.HasPrefix(name, strings.TrimSuffix(entry, "*")) {
				return true
			}
		case name == entry:
			return true
		}
	}
	return false
}
