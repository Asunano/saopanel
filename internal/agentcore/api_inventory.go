package agentcore

import (
	"bytes"
	"encoding/json"
	"errors"
	"net/http"
	"net/url"
	"strconv"
	"strings"

	"saopanel/internal/paths"
	"saopanel/pkg/agentapi"
	"saopanel/pkg/protocol"
)

// §8.2 inventory sections. The values are the `include` query tokens; the
// canonical order below is also the cache key order.
const (
	inventorySectionSites      = "sites"
	inventorySectionApps       = "apps"
	inventorySectionDatabases  = "databases"
	inventorySectionCron       = "cron"
	inventorySectionServices   = "services"
	inventorySectionContainers = "containers"
)

// inventoryInclude is the parsed `include` set. Only sites/apps are collectable
// in P1; the other four names are accepted so a future panel can ask now and
// get an honest warning instead of a 400.
type inventoryInclude struct {
	sites      bool
	apps       bool
	databases  bool
	cron       bool
	services   bool
	containers bool
}

// parseInventoryInclude accepts both spellings §8.2 allows: one comma-separated
// value and a repeated parameter. Unknown tokens are ignored (P1 ignores
// unknown query parameters rather than rejecting the request).
func parseInventoryInclude(values []string) inventoryInclude {
	var inc inventoryInclude
	for _, raw := range values {
		for _, name := range strings.Split(raw, ",") {
			switch strings.TrimSpace(name) {
			case inventorySectionSites:
				inc.sites = true
			case inventorySectionApps:
				inc.apps = true
			case inventorySectionDatabases:
				inc.databases = true
			case inventorySectionCron:
				inc.cron = true
			case inventorySectionServices:
				inc.services = true
			case inventorySectionContainers:
				inc.containers = true
			}
		}
	}
	return inc
}

// key is the canonical cache key. `include=sites,apps` and
// `include=sites&include=apps,apps` must hit the same entry, and the order in
// which the client listed them must not matter.
func (i inventoryInclude) key() string {
	var parts []string
	if i.sites {
		parts = append(parts, inventorySectionSites)
	}
	if i.apps {
		parts = append(parts, inventorySectionApps)
	}
	if i.databases {
		parts = append(parts, inventorySectionDatabases)
	}
	if i.cron {
		parts = append(parts, inventorySectionCron)
	}
	if i.services {
		parts = append(parts, inventorySectionServices)
	}
	if i.containers {
		parts = append(parts, inventorySectionContainers)
	}
	return strings.Join(parts, ",")
}

// inventoryFresh reads `fresh=1` (or `fresh=true`, the OpenAPI boolean form).
func inventoryFresh(q url.Values) bool {
	for _, raw := range q["fresh"] {
		switch strings.TrimSpace(raw) {
		case "1", "true":
			return true
		}
	}
	return false
}

// handleInventory answers GET /v1/inventory. The document is built at most once
// per 10s per include set; `fresh=1` rebuilds and therefore advances the etag.
// If-None-Match gets a bodyless 304, exactly like capabilities.
func (s *APIServer) handleInventory(w http.ResponseWriter, r *http.Request, rid string) {
	q := r.URL.Query()
	inc := parseInventoryInclude(q["include"])
	doc := s.inv.load(inc.key(), inventoryFresh(q), func(revision uint64) agentapi.Inventory {
		return s.buildInventory(inc, revision)
	})

	// The validator is set before the 304 so a conditional GET can be answered
	// without encoding a body; a 500 clears it because the failed body has no
	// representation this etag describes.
	w.Header().Set("ETag", doc.ETag)
	if etagMatches(r.Header.Get("If-None-Match"), doc.ETag) {
		w.WriteHeader(http.StatusNotModified)
		return
	}
	body, err := encodeInventoryEnvelope(agentapi.Envelope{OK: true, Data: doc, RequestID: rid})
	if errors.Is(err, errInventoryTooLarge) {
		w.Header().Del("ETag")
		writeAPIError(w, http.StatusInternalServerError, "internal",
			"inventory response exceeds the 4 MiB limit", rid)
		return
	}
	if err != nil {
		w.Header().Del("ETag")
		writeAPIError(w, http.StatusInternalServerError, "internal", "inventory could not be encoded", rid)
		return
	}
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(body)
}

// buildInventory assembles the document for one revision. A failing source adds
// a warning and leaves its zero; it never fails the whole response, because a
// partially readable node is still worth showing.
func (s *APIServer) buildInventory(inc inventoryInclude, revision uint64) agentapi.Inventory {
	doc := s.newInventoryDoc(revision)
	warn := newInventoryWarnings()

	// host is collected first: it is the part every dashboard needs and the
	// warning order is part of the response.
	s.collectInventoryHost(&doc, warn)
	s.collectInventorySections(inc, &doc, warn)

	doc.Warnings = warn.listOrNil()
	return doc
}

// newInventoryDoc fills the identity every inventory response carries, before
// any source is read.
func (s *APIServer) newInventoryDoc(revision uint64) agentapi.Inventory {
	return agentapi.Inventory{
		NodeID:          s.agent.NodeID(),
		AgentVersion:    s.agent.opts.Version,
		ProtocolVersion: protocol.Version,
		GeneratedAt:     s.now().UTC(),
		ETag:            inventoryETag(s.agent.NodeID(), revision),
	}
}

// collectInventoryHost adds the host snapshot. A nil collector only happens on
// a partially constructed agent (tests), where calling Snapshot would panic.
func (s *APIServer) collectInventoryHost(doc *agentapi.Inventory, warn *inventoryWarnings) {
	if s.agent.col != nil {
		doc.Host = inventoryHost(s.agent.Snapshot())
		return
	}
	warn.add(agentapi.WarningHostUnavailable, "host metrics are not available")
}

// collectInventorySections fills the filesystem-derived sections and the
// explicit placeholders. Every failure degrades to a warning plus a zero.
func (s *APIServer) collectInventorySections(inc inventoryInclude, doc *agentapi.Inventory, warn *inventoryWarnings) {
	layout := paths.Default()
	sites, err := siteSummaries(layout)
	if err != nil {
		s.log.Warn("inventory sites", "err", err)
		warn.add(agentapi.WarningSitesUnavailable, "the site configuration directory could not be read")
	} else if inc.sites {
		doc.Sites = sites
	}
	doc.Counts.Sites = len(sites)

	apps, err := appSummaries(layout)
	if err != nil {
		s.log.Warn("inventory apps", "err", err)
		warn.add(agentapi.WarningAppsUnavailable, "the application directory could not be read")
	} else if inc.apps {
		doc.Apps = apps
	}
	doc.Counts.Apps = len(apps)

	// P1 has no node database and no scheduler. counts stays 0 and the warning
	// says "unknown", so a client never renders a confident zero.
	warn.add(agentapi.WarningDatabaseNotMigrated,
		"node databases are not migrated yet; counts.databases is unknown, not empty")
	warn.add(agentapi.WarningCronNotMigrated,
		"the node scheduler is not migrated yet; counts.cron_tasks is unknown, not empty")

	// Services and containers are requested explicitly and answered with a
	// zeroed object plus a warning: P1 does not fork systemctl or open the
	// Docker socket, and a missing object would look like an old agent.
	if inc.services {
		doc.Services = &agentapi.ServiceCounts{}
		warn.add(agentapi.WarningServicesNotImplemented,
			"service state is not implemented by this agent yet")
	}
	if inc.containers {
		doc.Containers = &agentapi.ContainerCounts{}
		warn.add(agentapi.WarningContainersNotImplemented,
			"container state is not implemented by this agent yet")
	}
}

// inventoryETag is the §8.2 validator: quoted, node-scoped, and different for
// every build.
func inventoryETag(nodeID string, revision uint64) string {
	return `"inv:` + nodeID + `:` + strconv.FormatUint(revision, 10) + `"`
}

// encodeAPIEnvelope renders one envelope exactly like writeAPIJSON (no HTML
// escaping, one trailing newline) but returns the bytes, so the caller can
// check the 4 MiB bound and answer a 304 before any header is committed.
func encodeAPIEnvelope(env agentapi.Envelope) ([]byte, error) {
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(env); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

// errInventoryTooLarge is the §2.6 response bound. P1 data is orders of
// magnitude below it; the check exists so a pathological tree (tens of
// thousands of site files) fails as a JSON 500 instead of streaming a body the
// client is not allowed to receive.
var errInventoryTooLarge = errors.New("inventory response exceeds the 4 MiB limit")

// encodeInventoryEnvelope encodes and enforces the response bound in one place,
// so the handler and the test agree on what "too large" means.
func encodeInventoryEnvelope(env agentapi.Envelope) ([]byte, error) {
	body, err := encodeAPIEnvelope(env)
	if err != nil {
		return nil, err
	}
	if len(body) > maxJSONResponseBytes {
		return nil, errInventoryTooLarge
	}
	return body, nil
}
