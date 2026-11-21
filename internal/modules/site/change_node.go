package site

// The panel's side of the node conversation: the calls a change makes, and
// the ones a rollback makes.
//
// They live apart from the change itself because they are the same in every
// path: a change writes the file, a rollback writes it back, and a reconcile
// writes it again. One place that knows how to talk to the node is easier to
// reason about than three that each know a little.

import (
	"context"
	"encoding/json"

	sitemodel "saopanel/internal/site"
)

// deleteOnNode removes a site's configuration from the node.
//
// It is what a rollback of a create does: a site that was never there has no
// file to put back.
func (m *Module) deleteOnNode(ctx context.Context, siteID string) error {
	c, err := m.caller()
	if err != nil {
		return err
	}
	raw, err := json.Marshal(map[string]string{"id": siteID})
	if err != nil {
		return err
	}
	_, data, err := c.Call(ctx, "site.delete", raw)
	if err != nil {
		return linkError("site.delete", err)
	}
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

// applyOutcome is what the node reported back.
type applyOutcome struct {
	SHA256 string
}

// applyChange sends the configuration to the node.
//
// The node does the writing, the testing and the reloading, and puts the old
// file back if nginx refuses it. The panel never touches the file.
func (m *Module) applyChange(ctx context.Context, v sitemodel.Site, conf string) (applyOutcome, error) {
	c, err := m.caller()
	if err != nil {
		return applyOutcome{}, err
	}
	raw, err := json.Marshal(map[string]string{
		"id": v.ID, "conf": conf, "root": v.Root,
	})
	if err != nil {
		return applyOutcome{}, err
	}
	_, data, err := c.Call(ctx, "site.apply", raw)
	if err != nil {
		return applyOutcome{}, linkError("site.apply", err)
	}
	var res struct {
		OK     bool   `json:"ok"`
		Code   string `json:"code"`
		Msg    string `json:"msg"`
		SHA256 string `json:"sha256"`
	}
	if len(data) > 0 && json.Unmarshal(data, &res) == nil && !res.OK && res.Code != "" {
		return applyOutcome{}, &sitemodel.Error{CodeName: res.Code, Msg: res.Msg}
	}
	return applyOutcome{SHA256: res.SHA256}, nil
}

// applyConf writes a configuration on the node and reloads nginx.
//
// It is the same call a change makes: the node writes the file, tests it,
// reloads it, and puts the old file back if nginx refuses it. A rollback and
// a reconciliation both use it, and both mean the same thing - put these
// bytes on the node and make them the ones that are served.
func (m *Module) applyConf(ctx context.Context, siteID, conf string) error {
	c, err := m.caller()
	if err != nil {
		return err
	}
	raw, err := json.Marshal(map[string]string{"id": siteID, "conf": conf})
	if err != nil {
		return err
	}
	_, data, err := c.Call(ctx, "site.apply", raw)
	if err != nil {
		return linkError("site.apply", err)
	}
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

// nodeStat is what the node says about a site's file.
type nodeStat struct {
	Exists bool
	SHA256 string
	Size   int64
}

// statOnNode asks the node what is on disk for a site.
//
// The panel cannot read the file itself. The node is very often another
// machine, and a routine that assumed otherwise would work on a laptop and
// break on every real deployment.
func (m *Module) statOnNode(ctx context.Context, siteID string) (nodeStat, error) {
	c, err := m.caller()
	if err != nil {
		return nodeStat{}, err
	}
	raw, err := json.Marshal(map[string]string{"id": siteID})
	if err != nil {
		return nodeStat{}, err
	}
	_, data, err := c.Call(ctx, "site.stat", raw)
	if err != nil {
		return nodeStat{}, linkError("site.stat", err)
	}
	var res struct {
		OK     bool   `json:"ok"`
		Code   string `json:"code"`
		Msg    string `json:"msg"`
		Exists bool   `json:"exists"`
		SHA256 string `json:"sha256"`
		Size   int64  `json:"size"`
	}
	if len(data) > 0 && json.Unmarshal(data, &res) == nil && !res.OK && res.Code != "" {
		return nodeStat{}, &sitemodel.Error{CodeName: res.Code, Msg: res.Msg}
	}
	return nodeStat{Exists: res.Exists, SHA256: res.SHA256, Size: res.Size}, nil
}
