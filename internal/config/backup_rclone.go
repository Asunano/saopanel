package config

import "strings"

type RemoteRclone struct {
	RCURL    string `yaml:"rc_url" json:"rc_url,omitempty"`
	Username string `yaml:"username" json:"username,omitempty"`
	Password string `yaml:"password" json:"-"`
	Remote   string `yaml:"remote" json:"remote,omitempty"`
	Prefix   string `yaml:"prefix" json:"prefix,omitempty"`
}

type RemoteRcloneView struct {
	RCURLHost   string `json:"rc_url_host"`
	Remote      string `json:"remote"`
	Prefix      string `json:"prefix"`
	UsernameSet bool   `json:"username_set"`
	PasswordSet bool   `json:"password_set"`
}

func (r *RemoteRclone) normalize() {
	r.RCURL = strings.TrimSpace(r.RCURL)
	r.Username = strings.TrimSpace(r.Username)
	r.Password = strings.TrimSpace(r.Password)
	r.Remote = strings.TrimSpace(r.Remote)
	r.Prefix = strings.TrimSpace(r.Prefix)
}
