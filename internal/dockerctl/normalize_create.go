package dockerctl

// Normalizers for the two write paths that create or rename a container. They
// live in their own file to keep normalize.go inside the file budget, and
// because create is the only action with a nested spec.

import (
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
