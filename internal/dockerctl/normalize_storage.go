package dockerctl

// Volume and network request shapes. They are separate from normalize.go both
// for the file budget and because storage names share one grammar with
// containers but not one error message.

import (
	"saopanel/pkg/protocol"
)

// normalizeStorage validates a volume or network action and reports whether the
// action belonged here.
func normalizeStorage(req *protocol.DockerManageRequest) (bool, error) {
	switch req.Action {
	case protocol.DockerActionVolumes:
		if err := onlyEmptyExcept(req, "q", "limit", "offset"); err != nil {
			return true, err
		}
		return true, normalizeList(req)
	case protocol.DockerActionVolumeCreate:
		return true, normalizeStorageCreate(req, "存储卷名")
	case protocol.DockerActionVolumeRemove:
		return true, normalizeStorageRemove(req, "存储卷名")
	case protocol.DockerActionNetworkCreate:
		return true, normalizeNetworkCreate(req)
	case protocol.DockerActionNetworkRemove:
		return true, normalizeStorageRemove(req, "网络名")
	default:
		return false, nil
	}
}

func normalizeNetworkCreate(req *protocol.DockerManageRequest) error {
	if err := onlyEmptyExcept(req, "name", "driver"); err != nil {
		return err
	}
	name, err := NormalizeStorageName(req.Name, "网络名")
	if err != nil {
		return err
	}
	req.Name = name
	if req.Driver != "" && req.Driver != "bridge" {
		return requestInvalid("只支持创建 bridge 网络")
	}
	return nil
}

func normalizeStorageCreate(req *protocol.DockerManageRequest, label string) error {
	if err := onlyEmptyExcept(req, "name"); err != nil {
		return err
	}
	name, err := NormalizeStorageName(req.Name, label)
	if err != nil {
		return err
	}
	req.Name = name
	return nil
}

func normalizeStorageRemove(req *protocol.DockerManageRequest, label string) error {
	if err := onlyEmptyExcept(req, "id", "confirm", "force"); err != nil {
		return err
	}
	id, err := NormalizeStorageName(req.ID, label)
	if err != nil {
		return err
	}
	req.ID = id
	return normalizeConfirmField(req)
}
