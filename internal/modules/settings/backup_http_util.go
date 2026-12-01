package settings

import (
	"fmt"
	"strconv"
	"strings"

	"saopanel/internal/storage"
)

func keepEndpoint(current string, in *string, field string) (string, error) {
	value := strings.TrimSpace(*in)
	if value == "" {
		return strings.TrimSpace(current), nil
	}
	if isMaskedSecret(value) {
		return "", fmt.Errorf("%s: masked values cannot be written back; leave it blank to keep the existing value", field)
	}
	return value, nil
}

func keepSecret(current string, in *string, field string) (string, error) {
	value := strings.TrimSpace(*in)
	if value == "" {
		return strings.TrimSpace(current), nil
	}
	if isMaskedSecret(value) {
		return "", fmt.Errorf("%s: masked values cannot be written back; leave it blank to keep the existing value", field)
	}
	return value, nil
}

func isMaskedSecret(value string) bool {
	return strings.ContainsAny(value, "•●·…") || strings.Count(value, "*") >= 3
}

func normalizeObjectPrefix(raw string) (string, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return "site/", nil
	}
	raw = strings.TrimPrefix(raw, "/")
	if !strings.HasSuffix(raw, "/") {
		raw += "/"
	}
	if err := storage.ValidatePrefix(raw); err != nil {
		return "", err
	}
	for _, root := range []string{"site/", "database/", "test/"} {
		if strings.HasPrefix(raw, root) {
			return raw, nil
		}
	}
	return "", fmt.Errorf("prefix must be under site/, database/ or test/")
}

func parseObjectLimit(raw string) (int, error) {
	if strings.TrimSpace(raw) == "" {
		return 100, nil
	}
	n, err := strconv.Atoi(raw)
	if err != nil || n < 1 || n > maxRemoteObjects {
		return 0, fmt.Errorf("limit must be between 1 and %d", maxRemoteObjects)
	}
	return n, nil
}
