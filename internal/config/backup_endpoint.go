package config

import (
	"fmt"
	"net"
	"net/url"
	"strconv"
	"strings"

	"gopkg.in/yaml.v3"
)

func int64Node(v int64) *yaml.Node {
	return &yaml.Node{Kind: yaml.ScalarNode, Tag: "!!int", Value: strconv.FormatInt(v, 10)}
}

func remoteEndpointHost(raw string) string {
	u, err := validateRemoteEndpoint(raw)
	if err != nil {
		return ""
	}
	return u.Host
}

func validateRemoteEndpoint(raw string) (*url.URL, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return nil, fmt.Errorf("endpoint is required")
	}
	u, err := url.Parse(raw)
	if err != nil || u.Host == "" {
		return nil, fmt.Errorf("invalid endpoint")
	}
	if u.User != nil {
		return nil, fmt.Errorf("endpoint must not contain credentials")
	}
	if u.Scheme != "https" && !(u.Scheme == "http" && loopbackRemoteHost(u.Hostname())) {
		return nil, fmt.Errorf("endpoint must use https (loopback http is allowed for tests)")
	}
	if strings.ContainsAny(raw, "\x00\r\n") {
		return nil, fmt.Errorf("invalid endpoint characters")
	}
	return u, nil
}

func loopbackRemoteHost(host string) bool {
	host = strings.Trim(strings.ToLower(host), "[]")
	if host == "localhost" {
		return true
	}
	ip := net.ParseIP(host)
	return ip != nil && ip.IsLoopback()
}
