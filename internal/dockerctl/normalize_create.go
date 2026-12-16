package dockerctl

// Normalizers for the two write paths that create or rename a container. They
// live in their own file to keep normalize.go inside the file budget, and
// because create is the only action with a nested spec.

import (
	"crypto/rand"
	"encoding/hex"

	"saopanel/pkg/protocol"
)

// normalizeCreate validates the whole nested spec, so the agent receives one
// canonical form and the panel can audit exactly what will be created.
func normalizeCreate(req *protocol.DockerManageRequest) error {
	if err := onlyEmptyExcept(req, "spec"); err != nil {
		return err
	}
	return NormalizeCreateSpec(req.Spec)
}

func normalizeRename(req *protocol.DockerManageRequest) error {
	if err := onlyEmptyExcept(req, "id", "name"); err != nil {
		return err
	}
	if err := normalizeContainerField(req); err != nil {
		return err
	}
	name, err := NormalizeContainerRef(req.Name)
	if err != nil {
		return err
	}
	req.Name = name
	return nil
}

// GeneratedContainerName is the default name for a create with no name. It only
// has to satisfy the Docker container-name grammar and be unlikely to collide;
// the caller still owns the allowlist decision.
func GeneratedContainerName() string {
	var buf [6]byte
	if _, err := rand.Read(buf[:]); err != nil {
		return "sp-container"
	}
	return "sp-" + hex.EncodeToString(buf[:])
}
