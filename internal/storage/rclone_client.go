package storage

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
)

func (p *rcloneProvider) endpoint(op string) *url.URL {
	u := *p.base
	// A live rclone rcd (1.76) serves POST /operations/list, not the
	// /rc/operations/list form used by some documentation examples.
	u.Path = strings.TrimSuffix(u.Path, "/") + "/" + op
	u.RawPath = ""
	u.RawQuery = ""
	u.Fragment = ""
	return &u
}

func (p *rcloneProvider) call(ctx context.Context, op string, body, out any) error {
	raw, err := json.Marshal(body)
	if err != nil {
		return err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, p.endpoint(op).String(),
		strings.NewReader(string(raw)))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	res, err := p.send(req)
	if err != nil {
		return fmt.Errorf("storage: rclone %s: %w", op, err)
	}
	defer res.Body.Close()
	if err := p.responseError(res, op); err != nil {
		return err
	}
	if out == nil {
		return nil
	}
	if err := json.NewDecoder(io.LimitReader(res.Body, 16<<20)).Decode(out); err != nil {
		return fmt.Errorf("storage: decode rclone %s: %w", op, err)
	}
	return nil
}

func (p *rcloneProvider) send(req *http.Request) (*http.Response, error) {
	if p.user != "" || p.pass != "" {
		req.SetBasicAuth(p.user, p.pass)
	}
	req.Header.Set("User-Agent", "saopanel-backup")
	return p.client.Do(req)
}

func (p *rcloneProvider) responseError(res *http.Response, op string) error {
	if res.StatusCode >= 200 && res.StatusCode < 300 {
		return nil
	}
	var shape struct {
		Error string `json:"error"`
	}
	_ = json.NewDecoder(io.LimitReader(res.Body, 64<<10)).Decode(&shape)
	return &rcloneStatusError{Op: op, Status: res.StatusCode, Message: shape.Error}
}

type rcloneStatusError struct {
	Op      string
	Status  int
	Message string
}

func (e *rcloneStatusError) Error() string {
	if e.Message == "" {
		return fmt.Sprintf("storage: rclone %s failed with status %d", e.Op, e.Status)
	}
	return fmt.Sprintf("storage: rclone %s failed with status %d: %s", e.Op, e.Status, e.Message)
}
