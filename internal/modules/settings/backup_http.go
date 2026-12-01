package settings

// Remote backup settings: the panel edits the non-secret shape of
// backup.remote and performs explicit probe/list operations. Secret fields are
// write-only from the UI's perspective; GET returns only "configured" flags.

import (
	"context"
	"errors"
	"net/http"
	"sort"
	"strings"
	"time"

	backuppkg "saopanel/internal/backup"
	"saopanel/internal/config"
	"saopanel/internal/core/approval"
	"saopanel/internal/core/audit"
	"saopanel/internal/storage"
)

const maxRemoteObjects = 200

var errRemoteDisabled = errors.New("remote backup is disabled")

type remoteBackupResponse struct {
	config.RemoteBackupView
	RestartRequired bool `json:"restart_required"`
}

type remoteLocalRequest struct {
	Root   *string `json:"root"`
	Prefix *string `json:"prefix"`
}

type remoteS3Request struct {
	Endpoint  *string `json:"endpoint"`
	Region    *string `json:"region"`
	Bucket    *string `json:"bucket"`
	AccessKey *string `json:"access_key"`
	SecretKey *string `json:"secret_key"`
	PathStyle *bool   `json:"path_style"`
	Prefix    *string `json:"prefix"`
}

type remoteWebDAVRequest struct {
	BaseURL  *string `json:"base_url"`
	Username *string `json:"username"`
	Password *string `json:"password"`
	Prefix   *string `json:"prefix"`
}

type remoteRcloneRequest struct {
	RCURL    *string `json:"rc_url"`
	Username *string `json:"username"`
	Password *string `json:"password"`
	Remote   *string `json:"remote"`
	Prefix   *string `json:"prefix"`
}

type remoteBackupRequest struct {
	Provider   *string              `json:"provider"`
	Enabled    *bool                `json:"enabled"`
	AutoUpload *bool                `json:"auto_upload"`
	Retention  *int                 `json:"retention"`
	Keep       *int                 `json:"keep"`
	MaxBytes   *int64               `json:"max_bytes"`
	Local      *remoteLocalRequest  `json:"local"`
	S3         *remoteS3Request     `json:"s3"`
	WebDAV     *remoteWebDAVRequest `json:"webdav"`
	Rclone     *remoteRcloneRequest `json:"rclone"`
}

type remoteObjectList struct {
	Prefix    string           `json:"prefix"`
	Limit     int              `json:"limit"`
	Count     int              `json:"count"`
	Total     int              `json:"total"`
	Truncated bool             `json:"truncated"`
	Objects   []storage.Object `json:"objects"`
}

func (m *Module) handleRemoteBackupGet(w http.ResponseWriter, r *http.Request) {
	if !adminOnly(w, r) {
		return
	}
	if m.deps.ConfigPath == "" {
		writeError(w, http.StatusServiceUnavailable, "settings_unavailable", "panel config path is not wired")
		return
	}
	remote, dataDir, err := config.ReadRemoteBackup(m.deps.ConfigPath)
	if err != nil {
		m.deps.Logger.Error("read remote backup settings", "err", err)
		writeError(w, http.StatusInternalServerError, "settings_unavailable", "cannot read remote backup settings")
		return
	}
	writeJSON(w, http.StatusOK, remote.View(dataDir))
}

func (m *Module) handleRemoteBackupPut(w http.ResponseWriter, r *http.Request) {
	if !adminOnly(w, r) {
		return
	}
	if m.deps.ConfigPath == "" {
		writeError(w, http.StatusServiceUnavailable, "settings_unavailable", "panel config path is not wired")
		return
	}
	var req remoteBackupRequest
	if err := decodeStrict(r, &req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid_args", err.Error())
		return
	}
	current, dataDir, err := config.ReadRemoteBackup(m.deps.ConfigPath)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "settings_unavailable", "cannot read remote backup settings")
		return
	}
	merged, err := req.merge(current)
	if err != nil {
		writeError(w, http.StatusUnprocessableEntity, "invalid_args", err.Error())
		return
	}
	if err := config.ValidateRemoteBackup(merged, dataDir); err != nil {
		writeError(w, http.StatusUnprocessableEntity, "invalid_args", err.Error())
		return
	}
	if err := config.SaveRemoteBackup(m.deps.ConfigPath, merged); err != nil {
		m.deps.Logger.Error("save remote backup settings", "err", err)
		writeError(w, http.StatusInternalServerError, "save_failed", "cannot save remote backup settings")
		return
	}
	audit.Emit(r.Context(), audit.Event{
		Event:  "settings.backup_remote.updated",
		Module: Name,
		Actor:  approval.ActorFrom(r.Context()),
		Extra: map[string]any{
			"provider":            merged.Provider,
			"enabled":             merged.Enabled,
			"auto_upload":         merged.AutoUploadEnabled(),
			"retention":           merged.Retention,
			"keep":                merged.Keep,
			"max_bytes":           merged.MaxBytes,
			"s3_access_key_set":   merged.S3.AccessKey != "",
			"s3_secret_key_set":   merged.S3.SecretKey != "",
			"webdav_password_set": merged.WebDAV.Password != "",
			"rclone_password_set": merged.Rclone.Password != "",
		},
	})
	writeJSON(w, http.StatusOK, remoteBackupResponse{
		RemoteBackupView: merged.View(dataDir),
		RestartRequired:  true,
	})
}

func (m *Module) handleRemoteBackupTest(w http.ResponseWriter, r *http.Request) {
	if !adminOnly(w, r) {
		return
	}
	remote, err := m.openRemote()
	if err != nil {
		m.remoteSetupError(w, err)
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 2*time.Minute)
	defer cancel()
	key := "test/" + time.Now().UTC().Format("20060102T150405.000000000") + ".txt"
	if err := remote.TestConnection(ctx, key); err != nil {
		audit.Emit(r.Context(), audit.Event{
			Event: "settings.backup_remote.test_failed", Module: Name,
			Actor: approval.ActorFrom(r.Context()),
			Extra: map[string]any{"provider": remote.Name()},
		})
		writeError(w, http.StatusBadGateway, "remote_backup_test_failed", err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"ok": true, "provider": remote.Name(), "message": "连接成功，探针对象已删除",
	})
}

func (m *Module) handleRemoteObjects(w http.ResponseWriter, r *http.Request) {
	if !adminOnly(w, r) {
		return
	}
	remote, err := m.openRemote()
	if err != nil {
		m.remoteSetupError(w, err)
		return
	}
	prefix, err := normalizeObjectPrefix(r.URL.Query().Get("prefix"))
	if err != nil {
		writeError(w, http.StatusUnprocessableEntity, "invalid_prefix", err.Error())
		return
	}
	limit, err := parseObjectLimit(r.URL.Query().Get("limit"))
	if err != nil {
		writeError(w, http.StatusUnprocessableEntity, "invalid_limit", err.Error())
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 30*time.Second)
	defer cancel()
	objects, err := remote.Provider.List(ctx, prefix)
	if err != nil {
		writeError(w, http.StatusBadGateway, "remote_list_failed", err.Error())
		return
	}
	sort.Slice(objects, func(i, j int) bool {
		if objects[i].Modified.Equal(objects[j].Modified) {
			return objects[i].Key < objects[j].Key
		}
		return objects[i].Modified.After(objects[j].Modified)
	})
	total := len(objects)
	if len(objects) > limit {
		objects = objects[:limit]
	}
	writeJSON(w, http.StatusOK, remoteObjectList{
		Prefix: prefix, Limit: limit, Count: len(objects),
		Total: total, Truncated: total > len(objects), Objects: objects,
	})
}

func (m *Module) openRemote() (*backuppkg.Remote, error) {
	if m.deps.ConfigPath == "" {
		return nil, errors.New("panel config path is not wired")
	}
	cfg, err := config.Load(m.deps.ConfigPath)
	if err != nil {
		return nil, err
	}
	sc := cfg.Backup.Remote.StorageConfig(config.RemoteBackupLocalDir(cfg.DataDir))
	if !sc.Enabled {
		return nil, errRemoteDisabled
	}
	if err := sc.Validate(); err != nil {
		return nil, err
	}
	remote, err := backuppkg.NewRemote(sc)
	if err != nil {
		return nil, err
	}
	if remote == nil {
		return nil, storage.ErrNotConfigured
	}
	return remote, nil
}

func (m *Module) remoteSetupError(w http.ResponseWriter, err error) {
	if errors.Is(err, errRemoteDisabled) {
		writeError(w, http.StatusConflict, "remote_backup_disabled", "remote backup is disabled")
		return
	}
	writeError(w, http.StatusConflict, "remote_backup_unavailable", err.Error())
}

func (req remoteBackupRequest) merge(current config.RemoteBackup) (config.RemoteBackup, error) {
	if err := req.requireShape(); err != nil {
		return config.RemoteBackup{}, err
	}
	local, err := req.Local.merge()
	if err != nil {
		return config.RemoteBackup{}, err
	}
	s3, err := req.S3.merge(current.S3)
	if err != nil {
		return config.RemoteBackup{}, err
	}
	webdav, err := req.WebDAV.merge(current.WebDAV)
	if err != nil {
		return config.RemoteBackup{}, err
	}
	rclone, err := req.Rclone.merge(current.Rclone)
	if err != nil {
		return config.RemoteBackup{}, err
	}
	autoUpload := *req.AutoUpload
	return config.NormalizeRemoteBackup(config.RemoteBackup{
		Provider: *req.Provider, Enabled: *req.Enabled, AutoUpload: &autoUpload,
		Retention: *req.Retention, Keep: *req.Keep, MaxBytes: *req.MaxBytes,
		Local: local, S3: s3, WebDAV: webdav, Rclone: rclone,
	}), nil
}

func (req remoteBackupRequest) requireShape() error {
	if req.Provider == nil || req.Enabled == nil || req.AutoUpload == nil ||
		req.Retention == nil || req.Keep == nil || req.MaxBytes == nil ||
		req.Local == nil || req.S3 == nil || req.WebDAV == nil || req.Rclone == nil {
		return errors.New("all remote backup fields are required")
	}
	if req.Local.Root == nil || req.Local.Prefix == nil ||
		req.S3.Endpoint == nil || req.S3.Region == nil || req.S3.Bucket == nil ||
		req.S3.AccessKey == nil || req.S3.SecretKey == nil ||
		req.S3.PathStyle == nil || req.S3.Prefix == nil ||
		req.WebDAV.BaseURL == nil || req.WebDAV.Username == nil ||
		req.WebDAV.Password == nil || req.WebDAV.Prefix == nil ||
		req.Rclone.RCURL == nil || req.Rclone.Username == nil ||
		req.Rclone.Password == nil || req.Rclone.Remote == nil ||
		req.Rclone.Prefix == nil {
		return errors.New("all local, s3, webdav and rclone fields are required")
	}
	return nil
}

func (req remoteLocalRequest) merge() (config.RemoteLocal, error) {
	return config.RemoteLocal{
		Root: strings.TrimSpace(*req.Root), Prefix: strings.TrimSpace(*req.Prefix),
	}, nil
}

func (req remoteS3Request) merge(current config.RemoteS3) (config.RemoteS3, error) {
	endpoint, err := keepEndpoint(current.Endpoint, req.Endpoint, "s3.endpoint")
	if err != nil {
		return config.RemoteS3{}, err
	}
	access, err := keepSecret(current.AccessKey, req.AccessKey, "s3.access_key")
	if err != nil {
		return config.RemoteS3{}, err
	}
	secret, err := keepSecret(current.SecretKey, req.SecretKey, "s3.secret_key")
	if err != nil {
		return config.RemoteS3{}, err
	}
	return config.RemoteS3{
		Endpoint: endpoint, Region: strings.TrimSpace(*req.Region),
		Bucket: strings.TrimSpace(*req.Bucket), AccessKey: access, SecretKey: secret,
		PathStyle: *req.PathStyle, Prefix: strings.TrimSpace(*req.Prefix),
	}, nil
}

func (req remoteWebDAVRequest) merge(current config.RemoteWebDAV) (config.RemoteWebDAV, error) {
	baseURL, err := keepEndpoint(current.BaseURL, req.BaseURL, "webdav.base_url")
	if err != nil {
		return config.RemoteWebDAV{}, err
	}
	password, err := keepSecret(current.Password, req.Password, "webdav.password")
	if err != nil {
		return config.RemoteWebDAV{}, err
	}
	return config.RemoteWebDAV{
		BaseURL: baseURL, Username: strings.TrimSpace(*req.Username),
		Password: password, Prefix: strings.TrimSpace(*req.Prefix),
	}, nil
}
