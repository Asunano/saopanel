package bff

// Approval minting: a write reaches a node with a signed, single-use token that
// binds the node, the tool, the actor and the exact request bytes
// (docs/design/agent-api.md §4). This file only turns a ProxyRequest's Approval
// into the claim set and the header; the key itself lives in panelkey, and
// whether the write is allowed stays in internal/api.

import (
	"fmt"
	"net/http"
	"strings"
	"time"

	"saopanel/internal/core/panelkey"
	"saopanel/pkg/approvaltoken"
)

// ErrApprovalUnavailable means a call carrying Approval has no signer key to
// mint its token. It wraps ErrAgentAPIUnavailable so the panel answers 503, not
// 403: the browser may write, the panel just cannot prove it.
var ErrApprovalUnavailable = fmt.Errorf("%w: approval token unavailable", ErrAgentAPIUnavailable)

// approvalLifetime is §4.2's default approval window; its cap is 10 minutes.
const approvalLifetime = 5 * time.Minute

// Risk classes of §4.2. The BFF sets the class the panel route declares and the
// agent refuses a token whose class is not its own route's class.
const (
	ApprovalRiskWrite       = "write"
	ApprovalRiskDestructive = "destructive"
)

// Tool ids of the site surface (§3.7). The agent compares the claim verbatim
// against its route, so the spelling lives in one place here too: a typo would
// be approval_tool_mismatch instead of a write.
const (
	ApprovalToolSitesCreate      = "sites.create"
	ApprovalToolSitesUpdate      = "sites.update"
	ApprovalToolSitesDelete      = "sites.delete"
	ApprovalToolSitesRestore     = "sites.restore"
	ApprovalToolSitesCertificate = "sites.certificate"
	// ApprovalToolSitesCertificateIssue issues or renews a certificate (P3c).
	// It is its own token, not sites.certificate: the agent compares the claim
	// verbatim against its route, so a delete approval must never authorise an
	// ACME order, and an issue approval must never remove a row.
	ApprovalToolSitesCertificateIssue = "sites.certificate.issue"
	ApprovalToolSitesBackup           = "sites.backup"
	// ApprovalToolSitesBackupClone creates a new site from one archive (P3c).
	// A clone writes a new site row and root, but it touches no existing site
	// or backup, so the class is write.
	ApprovalToolSitesBackupClone = "sites.backup.clone"
	// ApprovalToolSitesBackupDelete retires one backup row and its archive
	// (P3c). It is its own token, not sites.backup: the agent compares the
	// claim verbatim against its route, so a create approval must never
	// authorise a delete.
	ApprovalToolSitesBackupDelete = "sites.backup.delete"
	// ApprovalToolSitesBackupRestore puts one archive's configuration and root
	// back (P3c). It is destructive, so the body carries confirm=<backup_id>
	// and the agent's verifier checks it before consuming the token.
	ApprovalToolSitesBackupRestore = "sites.backup.restore"
)

// ApprovalRequest is the approval one proxied call spends: the node it is bound
// to, the tool the agent checks against its route, and the audit identity. Risk
// is ApprovalRiskWrite or ApprovalRiskDestructive; empty means write.
//
// A destructive call must already carry its confirm field inside BodyBytes: the
// agent compares it with the id its route targets and the hash covers the raw
// body, so this type neither carries confirm nor lets it travel in a header.
type ApprovalRequest struct {
	NodeID string
	Tool   string
	Actor  string
	Risk   string
}

// SetSigner installs the panel key that mints approval tokens. The key is
// optional at construction so a panel whose key file is unreadable still
// starts; its writes then answer 503 rather than going out unapproved.
func (c *Client) SetSigner(k *panelkey.Key) { c.creds.signer = k }

// applyApproval puts the approval header on req: a signed token when the caller
// asked for one, and nothing at all when it did not. The browser's own
// X-Approval-Token is never trusted enough to forward: the BFF either mints its
// own or drops the header.
func (cr *credentials) applyApproval(req *http.Request, pr ProxyRequest) error {
	if pr.Approval == nil {
		req.Header.Del("X-Approval-Token")
		return nil
	}
	return cr.signApproval(req, pr.Approval, pr.BodyBytes)
}

// signApproval mints this call's token and sets it on req. The hash binds the
// method, the request target and the raw body, so the agent recomputes it from
// exactly the bytes it received; a streamed Body cannot be bound that way and is
// hashed as empty, which is why approval calls pass BodyBytes.
func (cr *credentials) signApproval(req *http.Request, a *ApprovalRequest, body []byte) error {
	if cr.signer == nil {
		return fmt.Errorf("%w: no panel signing key is loaded", ErrApprovalUnavailable)
	}
	jti, err := approvaltoken.NewJTI()
	if err != nil {
		return fmt.Errorf("%w: mint jti: %v", ErrApprovalUnavailable, err)
	}
	now := time.Now()
	risk := strings.TrimSpace(a.Risk)
	if risk == "" {
		risk = ApprovalRiskWrite
	}
	token, err := cr.signer.Sign(approvaltoken.Claims{
		Issuer: "saopanel", Audience: "agent:" + a.NodeID, ClientID: "local",
		ApprovalID: "panel:" + jti, Tool: a.Tool, NodeID: a.NodeID, Actor: a.Actor,
		Role: "admin", Risk: risk,
		ArgsHash: approvaltoken.ArgsHash(req.Method, req.URL.RequestURI(), body),
		IssuedAt: now.Unix(), ExpiresAt: now.Add(approvalLifetime).Unix(), JTI: jti,
	})
	if err != nil {
		return fmt.Errorf("%w: sign approval: %v", ErrApprovalUnavailable, err)
	}
	req.Header.Set("X-Approval-Token", token)
	return nil
}
