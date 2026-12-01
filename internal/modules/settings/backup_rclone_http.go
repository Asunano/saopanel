package settings

import (
	"strings"

	"saopanel/internal/config"
)

func (req remoteRcloneRequest) merge(current config.RemoteRclone) (config.RemoteRclone, error) {
	rcURL, err := keepEndpoint(current.RCURL, req.RCURL, "rclone.rc_url")
	if err != nil {
		return config.RemoteRclone{}, err
	}
	username, err := keepSecret(current.Username, req.Username, "rclone.username")
	if err != nil {
		return config.RemoteRclone{}, err
	}
	password, err := keepSecret(current.Password, req.Password, "rclone.password")
	if err != nil {
		return config.RemoteRclone{}, err
	}
	remote, err := keepEndpoint(current.Remote, req.Remote, "rclone.remote")
	if err != nil {
		return config.RemoteRclone{}, err
	}
	return config.RemoteRclone{
		RCURL: rcURL, Username: username, Password: password,
		Remote: remote, Prefix: strings.TrimSpace(*req.Prefix),
	}, nil
}
