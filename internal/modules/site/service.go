package site

// The module's rules: validate, remember, and make the agent prove it.
//
// Order matters and is the same for every write:
//
//	normalize → claim check → render → apply (agent: write, -t, reload)
//	          → persist the row → on persist failure, put the file back
//
// Apply first, persist second: a config nginx refused must never become a row,
// because the row is what the list believes. The reverse failure - a file
// applied but not recorded - is repaired by re-saving, so it is reported
// loudly instead of being hidden.

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"sort"
	"strconv"
	"strings"
	"time"

	sitemodel "saopanel/internal/site"
)

// NginxState is what `nginx -T` said, for the page banner. A panel whose nginx
// is missing still lists its rows: the model is the panel's, the dump is the
// host's.
type NginxState struct {
	OK   bool   `json:"ok"`
	Code string `json:"code,omitempty"`
	Msg  string `json:"msg,omitempty"`
	Bin  string `json:"bin,omitempty"`
}

// ListResult is the page payload.
type ListResult struct {
	Sites []sitemodel.Site `json:"sites"`
	Count int              `json:"count"`
	Nginx NginxState       `json:"nginx"`
	// Extras carries the per-site aggregates the list shows beside a row,
	// keyed by site id: how many backups the catalog holds and when the
	// certificate expires. A site missing from the map has no answer, which
	// the UI shows as unknown rather than as zero.
	Extras map[string]SiteExtra `json:"extras"`
	// ConfDir and WebRoot let the UI show the real paths instead of guessing
	// them from each other: the conf dir is under the data directory, the web
	// root is not, and a form that derives one from the other shows a default
	// the server will not use.
	ConfDir string `json:"conf_dir"`
	WebRoot string `json:"web_root"`
}

// List returns every site, annotated with what nginx actually loaded.
func (m *Module) List(ctx context.Context) (ListResult, error) {
	st, err := m.store()
	if err != nil {
		return ListResult{}, err
	}
	rows, err := st.List(ctx)
	if err != nil {
		return ListResult{}, err
	}
	blocks, state := m.nginx(ctx)
	annotate(rows, blocks, m.confDir(), m.deps.HTTPPort, m.deps.TLSPort)
	// The two extra columns are an annotation, not a rule: a list that cannot
	// count backups is still the list of sites, and losing the page to a
	// failed aggregate would hide the rows it is about.
	extras, err := m.extras(ctx, siteIDs(rows))
	if err != nil {
		m.log().Warn("site.list.extras", "err", err)
		extras = nil
	}
	return ListResult{Sites: rows, Count: len(rows), Nginx: state, Extras: extras,
		ConfDir: m.confDir(), WebRoot: m.webRoot()}, nil
}

// Get returns one site.
func (m *Module) Get(ctx context.Context, id string) (sitemodel.Site, error) {
	st, err := m.store()
	if err != nil {
		return sitemodel.Site{}, err
	}
	v, err := st.Get(ctx, id)
	if err != nil {
		return sitemodel.Site{}, err
	}
	blocks, _ := m.nginx(ctx)
	rows := []sitemodel.Site{v}
	annotate(rows, blocks, m.confDir(), m.deps.HTTPPort, m.deps.TLSPort)
	return rows[0], nil
}

// Save creates or updates a site and returns the row plus warnings the write
// could not fix (a server_name that another file already claims).
//
// It is a thin wrapper over Change, and it has to be: a save that skipped the
// version history would leave sp_sites.version where it was while the file on
// the host changed, and the next change would take the wrong base. The
// version history is not something a save can opt out of.
func (m *Module) Save(ctx context.Context, in sitemodel.Site) (sitemodel.Site, []string, error) {
	res, err := m.Change(ctx, ChangeInput{
		Site:  in,
		Actor: "panel",
		Tool:  "site.save",
	})
	if err != nil {
		return sitemodel.Site{}, nil, err
	}
	return res.Site, res.Warnings, nil
}

// Delete removes the file and the row. It never removes the web root: the
// directory is the operator's data, and a panel that deletes content on a
// misplaced click is worse than one that leaves a directory behind.
//
// The configuration is kept, not destroyed: it goes to the trash and waits
// there for thirty days, so a delete that was a mistake can be taken back.
func (m *Module) Delete(ctx context.Context, id string) error {
	return m.Archive(ctx, id)
}

// Probe asks nginx on loopback for the site's own Host header.
//
// Loopback plus Host is deliberate: DNS for a new domain usually is not
// pointed yet, and the question this answers is "did nginx pick my file up",
// not "is the internet reachable".
func (m *Module) Probe(ctx context.Context, id string) (sitemodel.Probe, error) {
	v, err := m.Get(ctx, id)
	if err != nil {
		return sitemodel.Probe{}, err
	}
	domain := ""
	if len(v.Domains) > 0 {
		domain = v.Domains[0]
	}
	if domain == "" {
		return sitemodel.Probe{Error: "the site has no domain"}, nil
	}
	port := m.deps.HTTPPort
	if port == 0 {
		port = v.Listen
	}
	url := "http://" + net.JoinHostPort("127.0.0.1", strconv.Itoa(port)) + "/"
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return sitemodel.Probe{}, err
	}
	req.Host = domain
	started := time.Now()
	resp, err := m.deps.Client.Do(req)
	took := time.Since(started).Milliseconds()
	if err != nil {
		return sitemodel.Probe{Error: err.Error(), TookMS: took}, nil
	}
	defer resp.Body.Close()
	return sitemodel.Probe{Status: resp.StatusCode, OK: resp.StatusCode >= 200 && resp.StatusCode < 400, TookMS: took}, nil
}

// Preview renders the file without touching the host. The UI shows it so the
// operator can read what will be written before it is.
func (m *Module) Preview(_ context.Context, id string, in sitemodel.Site) (string, error) {
	v := in
	if id != "" {
		v.ID = id
	}
	normalized, err := sitemodel.Normalize(v, m.deps.WebRoot)
	if err != nil {
		return "", err
	}
	return m.renderSite(normalized)
}

// claimCheck refuses two rows for one domain. nginx would accept it with a
// warning and serve whichever file loaded first, which is how "why is my site
// showing someone else's page" bugs are born.
func (m *Module) claimCheck(ctx context.Context, st Store, v sitemodel.Site) error {
	for _, d := range v.Domains {
		owner, err := st.DomainOwner(ctx, d, v.ID)
		if err != nil {
			return err
		}
		if owner != "" {
			return &sitemodel.Error{CodeName: "domain_taken",
				Msg: fmt.Sprintf("%s already belongs to site %s", d, owner)}
		}
	}
	return nil
}

// conflicts reports server_names that another file already declares. It is a
// warning, not a refusal: replacing an existing vhost is a legitimate reason to
// save anyway, and the operator is the one who knows.
func (m *Module) conflicts(ctx context.Context, v sitemodel.Site) []string {
	blocks, state := m.nginx(ctx)
	if !state.OK {
		return nil
	}
	httpPort := m.deps.HTTPPort
	if httpPort == 0 {
		httpPort = v.Listen
	}
	tlsPort := m.deps.TLSPort
	if tlsPort == 0 {
		tlsPort = 443
	}
	own := m.confPath(v.ID)
	var out []string
	for _, b := range blocks {
		if b.File == own {
			continue
		}
		if !b.ListensOn(httpPort) && !(v.TLS && b.ListensOn(tlsPort)) {
			continue
		}
		for _, d := range v.Domains {
			if contains(b.ServerNames, d) {
				out = append(out, fmt.Sprintf("%s is also served by %s", d, b.File))
				break
			}
		}
	}
	sort.Strings(out)
	return out
}

// callTool is the one door to the node, and the one place a node's failure code
// becomes this module's error.
func (m *Module) callTool(ctx context.Context, name string, args any) error {
	c, err := m.caller()
	if err != nil {
		return err
	}
	raw, err := json.Marshal(args)
	if err != nil {
		return err
	}
	_, data, err := c.Call(ctx, name, raw)
	if err != nil {
		return linkError(name, err)
	}
	// A site result can also say "no" while the transport said "yes": the agent
	// answers ok:false for a config nginx rejected. Read the envelope either
	// way, so a future agent version that reports in-band keeps working.
	var res struct {
		OK   bool   `json:"ok"`
		Code string `json:"code"`
		Msg  string `json:"msg"`
	}
	if len(data) > 0 && json.Unmarshal(data, &res) == nil && !res.OK && res.Code != "" {
		return &sitemodel.Error{CodeName: res.Code, Msg: res.Msg}
	}
	return nil
}

// nginx returns the parsed dump, or the reason there is none.
func (m *Module) nginx(ctx context.Context) ([]sitemodel.ServerBlock, NginxState) {
	c, err := m.caller()
	if err != nil {
		return nil, NginxState{Code: CodeNoAgent, Msg: err.Error()}
	}
	_, data, err := c.Call(ctx, "site.read", nil)
	if err != nil {
		var coded interface{ Code() string }
		state := NginxState{Msg: err.Error()}
		if asCoded(err, &coded) {
			state.Code = coded.Code()
		}
		return nil, state
	}
	var res struct {
		OK   bool   `json:"ok"`
		Code string `json:"code"`
		Msg  string `json:"msg"`
		Dump string `json:"dump"`
		Bin  string `json:"bin"`
	}
	if err := json.Unmarshal(data, &res); err != nil {
		return nil, NginxState{Code: "internal", Msg: "cannot read the agent's answer: " + err.Error()}
	}
	if !res.OK {
		return nil, NginxState{Code: res.Code, Msg: res.Msg, Bin: res.Bin}
	}
	return sitemodel.ParseDump(res.Dump), NginxState{OK: true, Bin: res.Bin}
}

func (m *Module) confDir() string { return strings.TrimSuffix(m.deps.ConfDir, "/") }

func (m *Module) webRoot() string { return strings.TrimSuffix(m.deps.WebRoot, "/") }

func (m *Module) confPath(id string) string {
	return m.confDir() + "/" + sitemodel.ConfigFileName(id)
}

func (m *Module) log() *slog.Logger { return m.deps.Logger }
