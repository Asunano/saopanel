package api

// P9-4 external SSH targets: CRUD, host-key probe/confirm. The credential is
// accepted once, sealed by the sshtargets service and never echoed; no handler
// here logs a request body.

import (
	"errors"
	"net/http"
	"strings"

	"github.com/go-chi/chi/v5"

	"saopanel/internal/core/audit"
	"saopanel/internal/core/sshtargets"
)

const (
	apiPathSSHTargets = "/v1/ssh-targets"
	moduleSSH         = "ssh"
)

func mountSSHTargetRoutes(r chi.Router, o Options) {
	g := r.With(o.requireAdminSession)
	g.Get(apiPathSSHTargets, o.handleSSHTargetList)
	g.Post(apiPathSSHTargets, o.handleSSHTargetCreate)
	g.Put(apiPathSSHTargets+"/{id}", o.handleSSHTargetUpdate)
	g.Delete(apiPathSSHTargets+"/{id}", o.handleSSHTargetDelete)
	g.Post(apiPathSSHTargets+"/{id}/probe", o.handleSSHTargetProbe)
	g.Post(apiPathSSHTargets+"/{id}/host-key", o.handleSSHTargetConfirm)
	g.Post(apiPathSSHTargets+"/{id}/tickets", o.handleSSHTargetTicket)
	g.Get(apiPathSSHTargets+"/ws", o.handleSSHTargetWS)
}

type sshTargetRequest struct {
	Name       string `json:"name"`
	Host       string `json:"host"`
	Port       int    `json:"port"`
	User       string `json:"user"`
	AuthType   string `json:"auth_type"`
	Password   string `json:"password"`
	PrivateKey string `json:"private_key"`
	KnownHosts string `json:"known_hosts"`
	ProxyJump  string `json:"proxy_jump"`
}

func (r sshTargetRequest) input() sshtargets.Input {
	secret := r.Password
	if r.AuthType == string(sshtargets.AuthKey) {
		secret = r.PrivateKey
	}
	return sshtargets.Input{
		Name: r.Name, Host: r.Host, Port: r.Port, User: r.User,
		AuthType: sshtargets.AuthType(strings.TrimSpace(r.AuthType)),
		Secret:   secret, KnownHosts: r.KnownHosts, ProxyJump: r.ProxyJump,
	}
}

type sshTargetListResponse struct {
	Targets []sshtargets.View `json:"targets"`
}

type sshTargetResponse struct {
	Target sshtargets.View `json:"target"`
}

type sshProbeResponse struct {
	Probe sshtargets.ProbeResult `json:"probe"`
}

type sshConfirmRequest struct {
	Fingerprint string `json:"fingerprint"`
}

func (o Options) sshService(w http.ResponseWriter) (*sshtargets.Service, bool) {
	if o.SSH == nil {
		writeError(w, http.StatusServiceUnavailable, "ssh_unavailable",
			"external SSH targets are not wired on this panel")
		return nil, false
	}
	return o.SSH, true
}

func (o Options) handleSSHTargetList(w http.ResponseWriter, r *http.Request) {
	svc, ok := o.sshService(w)
	if !ok {
		return
	}
	targets, err := svc.List(r.Context())
	if err != nil {
		o.Logger.Error("list ssh targets", "err", err)
		writeError(w, http.StatusInternalServerError, "internal", "cannot list SSH targets")
		return
	}
	writeJSON(w, http.StatusOK, sshTargetListResponse{Targets: targets})
}

func (o Options) handleSSHTargetCreate(w http.ResponseWriter, r *http.Request) {
	svc, ok := o.sshService(w)
	if !ok {
		return
	}
	var req sshTargetRequest
	if err := decodeJSON(r, &req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid_json", "invalid request body")
		return
	}
	view, err := svc.Create(r.Context(), req.input(), actorName(r))
	if err != nil {
		o.writeSSHTargetError(w, "create", err)
		return
	}
	o.emitSSHAudit(r, "ssh.target.created", view, nil)
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, http.StatusCreated, sshTargetResponse{Target: view})
}

func (o Options) handleSSHTargetUpdate(w http.ResponseWriter, r *http.Request) {
	svc, ok := o.sshService(w)
	if !ok {
		return
	}
	var req sshTargetRequest
	if err := decodeJSON(r, &req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid_json", "invalid request body")
		return
	}
	id := chi.URLParam(r, "id")
	view, err := svc.Update(r.Context(), id, req.input())
	if err != nil {
		o.writeSSHTargetError(w, "update", err)
		return
	}
	o.emitSSHAudit(r, "ssh.target.updated", view, nil)
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, http.StatusOK, sshTargetResponse{Target: view})
}

func (o Options) handleSSHTargetDelete(w http.ResponseWriter, r *http.Request) {
	svc, ok := o.sshService(w)
	if !ok {
		return
	}
	id := chi.URLParam(r, "id")
	view, err := svc.Get(r.Context(), id)
	if err != nil {
		o.writeSSHTargetError(w, "delete", err)
		return
	}
	if err := svc.Delete(r.Context(), id); err != nil {
		o.writeSSHTargetError(w, "delete", err)
		return
	}
	o.emitSSHAudit(r, "ssh.target.deleted", view, nil)
	w.WriteHeader(http.StatusNoContent)
}

func (o Options) handleSSHTargetProbe(w http.ResponseWriter, r *http.Request) {
	svc, ok := o.sshService(w)
	if !ok {
		return
	}
	probe, err := svc.Probe(r.Context(), chi.URLParam(r, "id"))
	if err != nil {
		o.writeSSHTargetError(w, "probe", err)
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, http.StatusOK, sshProbeResponse{Probe: probe})
}

func (o Options) handleSSHTargetConfirm(w http.ResponseWriter, r *http.Request) {
	svc, ok := o.sshService(w)
	if !ok {
		return
	}
	var req sshConfirmRequest
	if err := decodeJSON(r, &req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid_json", "invalid request body")
		return
	}
	id := chi.URLParam(r, "id")
	probe, err := svc.ConfirmHostKey(r.Context(), id, req.Fingerprint)
	if err != nil {
		o.writeSSHTargetError(w, "confirm host key", err)
		return
	}
	view := sshtargets.View{ID: id, Host: probe.Host, Port: probe.Port}
	if full, err := svc.Get(r.Context(), id); err == nil {
		view = full
	}
	o.emitSSHAudit(r, "ssh.target.host_key.confirmed", view, map[string]any{
		"fingerprint": probe.Fingerprint,
	})
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, http.StatusOK, sshProbeResponse{Probe: probe})
}

func (o Options) emitSSHAudit(r *http.Request, event string, view sshtargets.View,
	extra map[string]any) {
	fields := map[string]any{
		"target_id": view.ID, "name": view.Name, "host": view.Host,
		"port": view.Port, "user": view.User, "auth_type": view.AuthType,
	}
	for k, v := range extra {
		fields[k] = v
	}
	audit.Emit(r.Context(), audit.Event{
		Event: event, Module: moduleSSH, Actor: actorName(r), Extra: fields,
	})
}

// writeSSHTargetError maps the service's typed failures. A dial error keeps its
// detail in the panel log; the browser gets a stable code and a generic text,
// because the wrapped error may name a host but must never name a credential.
func (o Options) writeSSHTargetError(w http.ResponseWriter, action string, err error) {
	var fe *sshtargets.FieldError
	switch {
	case errors.As(err, &fe):
		writeError(w, http.StatusUnprocessableEntity, "ssh_target_invalid", fe.Error())
	case errors.Is(err, sshtargets.ErrNotFound):
		writeError(w, http.StatusNotFound, "ssh_target_not_found", "no such SSH target")
	case errors.Is(err, sshtargets.ErrNameExists):
		writeError(w, http.StatusConflict, "ssh_target_conflict", "an SSH target with that name already exists")
	case errors.Is(err, sshtargets.ErrHostKeyUnconfirmed):
		writeError(w, http.StatusPreconditionRequired, "ssh_target_host_key_unconfirmed",
			"the host key is not confirmed; probe it and accept the fingerprint first")
	case errors.Is(err, sshtargets.ErrHostKeyMismatch):
		writeError(w, http.StatusConflict, "ssh_target_host_key_mismatch",
			"the host key does not match the confirmed fingerprint")
	case errors.Is(err, sshtargets.ErrAuthFailed):
		writeError(w, http.StatusBadGateway, "ssh_target_auth_failed",
			"the SSH server rejected the configured credential")
	case errors.Is(err, sshtargets.ErrUnreachable):
		writeError(w, http.StatusBadGateway, "ssh_target_unreachable",
			"the SSH target is not reachable")
	case errors.Is(err, sshtargets.ErrKeyMissing):
		writeError(w, http.StatusServiceUnavailable, "ssh_key_missing",
			"the SSH credential key file is missing; restore state/secrets/ssh.key")
	case errors.Is(err, sshtargets.ErrLimit):
		writeError(w, http.StatusTooManyRequests, "ssh_target_limit",
			"this SSH target already has the maximum number of terminals")
	case errors.Is(err, sshtargets.ErrTicketInvalid):
		writeError(w, http.StatusUnauthorized, "ssh_terminal_ticket_invalid",
			"the SSH terminal ticket is invalid, expired or already used")
	default:
		o.Logger.Warn("ssh target operation failed", "action", action, "err", err)
		writeError(w, http.StatusInternalServerError, "internal", "the SSH target operation failed")
	}
}
