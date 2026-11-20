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
	annotate(rows, blocks, m.confDir())
	return ListResult{Sites: rows, Count: len(rows), Nginx: state,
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
	annotate(rows, blocks, m.confDir())
	return rows[0], nil
}

// Save creates or updates a site and returns the row plus warnings the write
// could not fix (a server_name that another file already claims).
func (m *Module) Save(ctx context.Context, in sitemodel.Site) (sitemodel.Site, []string, error) {
	st, err := m.store()
	if err != nil {
		return sitemodel.Site{}, nil, err
	}
	v, err := sitemodel.Normalize(in, m.deps.WebRoot)
	if err != nil {
		return sitemodel.Site{}, nil, err
	}
	prev, hadPrev, err := m.previous(ctx, st, v.ID)
	if err != nil {
		return sitemodel.Site{}, nil, err
	}
	if err := m.claimCheck(ctx, st, v); err != nil {
		return sitemodel.Site{}, nil, err
	}
	conf, err := sitemodel.Render(v, m.deps.LogDir)
	if err != nil {
		return sitemodel.Site{}, nil, err
	}
	warnings := m.conflicts(ctx, v)
	if err := m.apply(ctx, v, conf); err != nil {
		return sitemodel.Site{}, nil, err
	}
	saved, err := st.Save(ctx, v)
	if err != nil {
		m.revert(ctx, v.ID, prev, hadPrev)
		return sitemodel.Site{}, nil, fmt.Errorf("the config was applied but not recorded: %w", err)
	}
	m.log().Info("site.save", "id", saved.ID, "domains", strings.Join(saved.Domains, ","),
		"root", saved.Root, "created", !hadPrev)
	return saved, warnings, nil
}

// Delete removes the file and the row. It never removes the web root: the
// directory is the operator's data, and a panel that deletes content on a
// misplaced click is worse than one that leaves a directory behind.
func (m *Module) Delete(ctx context.Context, id string) error {
	st, err := m.store()
	if err != nil {
		return err
	}
	v, err := st.Get(ctx, id)
	if err != nil {
		return err
	}
	if err := m.callTool(ctx, "site.delete", map[string]string{"id": v.ID}); err != nil {
		return err
	}
	if err := st.Delete(ctx, v.ID); err != nil {
		return fmt.Errorf("the config was removed but the row was not: %w", err)
	}
	m.log().Info("site.delete", "id", v.ID, "root_kept", v.Root)
	return nil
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
	url := "http://" + net.JoinHostPort("127.0.0.1", strconv.Itoa(v.Listen)) + "/"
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
	return sitemodel.Render(normalized, m.deps.LogDir)
}

// previous reads the row a save is about to replace, and renders it so a failed
// persist can be undone.
func (m *Module) previous(ctx context.Context, st Store, id string) (sitemodel.Site, bool, error) {
	old, err := st.Get(ctx, id)
	switch {
	case err == nil:
		return old, true, nil
	case isNotFound(err):
		return sitemodel.Site{}, false, nil
	default:
		return sitemodel.Site{}, false, err
	}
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
	own := m.confPath(v.ID)
	var out []string
	for _, b := range blocks {
		if b.File == own {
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

// apply sends the rendered file to the agent, which owns -t and reload.
func (m *Module) apply(ctx context.Context, v sitemodel.Site, conf string) error {
	return m.callTool(ctx, "site.apply", map[string]string{
		"id": v.ID, "conf": conf, "root": v.Root,
	})
}

// revert puts the previous file back after the row failed to persist.
func (m *Module) revert(ctx context.Context, id string, prev sitemodel.Site, hadPrev bool) {
	if !hadPrev {
		if err := m.callTool(ctx, "site.delete", map[string]string{"id": id}); err != nil {
			// The row is gone but the file serves; the next save reconciles.
			m.log().Error("site.revert.delete", "id", id, "err", err)
		}
		return
	}
	conf, err := sitemodel.Render(prev, m.deps.LogDir)
	if err == nil {
		err = m.apply(ctx, prev, conf)
	}
	if err != nil {
		m.log().Error("site.revert.apply", "id", id, "err", err)
	}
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
