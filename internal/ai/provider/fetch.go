package provider

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"sort"
	"strings"
	"time"

	"saopanel/internal/ai/endpoint"
)

// Model discovery for the settings page: GET {base}/models is the one listing
// contract every OpenAI-compatible gateway answers. Ollama also serves it under
// /v1, and its native /api/tags is the fallback when the gateway is old.
//
// FetchModels never returns the key, and errors carry only the status code: an
// upstream body can echo a request (including the Authorization header) and
// this layer has no business copying that into a toast.

// ErrFetchFailed is a discovery failure the page can show verbatim.
var ErrFetchFailed = errors.New("无法读取上游模型列表")

// FetchDraftModels is the saved-channel-independent form: the "add provider"
// dialog asks before the channel exists. It validates the URL with the same
// rule the save path uses, so a draft cannot probe somewhere a channel cannot
// be stored.
func (s *Service) FetchDraftModels(ctx context.Context, kind, baseURL, key string) ([]string, error) {
	normalized, err := endpoint.NormalizeBaseURL(baseURL)
	if err != nil {
		return nil, err
	}
	return FetchModels(ctx, kind, normalized, key)
}

// FetchModels is the stateless form: it also serves the "add provider" dialog,
// where the channel has not been saved yet.
func FetchModels(ctx context.Context, kind, baseURL, key string) ([]string, error) {
	normalized, err := normalizeFetchURL(baseURL)
	if err != nil {
		return nil, err
	}
	ids, openAIErr := getModelIDs(ctx, normalized+"/models", key)
	if openAIErr == nil && len(ids) > 0 {
		return ids, nil
	}
	if strings.EqualFold(strings.TrimSpace(kind), KindOllama) {
		if tags, tagErr := getModelIDs(ctx, ollamaTagsURL(normalized), key); tagErr == nil && len(tags) > 0 {
			return tags, nil
		}
	}
	if openAIErr != nil {
		return nil, fmt.Errorf("%w：%v", ErrFetchFailed, openAIErr)
	}
	return ids, nil // an empty list is a fact the operator can act on, not an error
}

func normalizeFetchURL(raw string) (string, error) {
	base := strings.TrimSpace(raw)
	base = strings.TrimSuffix(base, "/")
	return base, nil
}

// ollamaTagsURL maps .../v1 to the native tags endpoint on the same host.
func ollamaTagsURL(baseURL string) string {
	root := strings.TrimSuffix(baseURL, "/v1")
	return root + "/api/tags"
}

type modelRow struct {
	ID   string `json:"id"`
	Name string `json:"name"`
}

// getModelIDs reads one listing endpoint and accepts both shapes seen in the
// wild: {"data":[{"id":...}]} (OpenAI) and {"models":[{"name":...}]} (Ollama).
func getModelIDs(ctx context.Context, url, key string) ([]string, error) {
	body, err := httpGetJSON(ctx, url, key)
	if err != nil {
		return nil, err
	}
	var payload struct {
		Data   []modelRow `json:"data"`
		Models []modelRow `json:"models"`
	}
	if err := json.Unmarshal(body, &payload); err != nil {
		return nil, fmt.Errorf("上游返回的不是模型列表")
	}
	out := make([]string, 0, len(payload.Data)+len(payload.Models))
	for _, row := range append(payload.Data, payload.Models...) {
		name := strings.TrimSpace(row.ID)
		if name == "" {
			name = strings.TrimSpace(row.Name)
		}
		if name != "" {
			out = append(out, name)
		}
	}
	return dedupeSorted(out), nil
}

func httpGetJSON(ctx context.Context, url, key string) ([]byte, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return nil, fmt.Errorf("地址不合规")
	}
	req.Header.Set("Accept", "application/json")
	if strings.TrimSpace(key) != "" {
		req.Header.Set("Authorization", "Bearer "+strings.TrimSpace(key))
	}
	client := &http.Client{Timeout: 12 * time.Second}
	resp, err := client.Do(req)
	if err != nil {
		return nil, fmt.Errorf("无法连接上游")
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode > 299 {
		return nil, fmt.Errorf("上游返回 HTTP %d", resp.StatusCode)
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if err != nil {
		return nil, fmt.Errorf("读取上游响应失败")
	}
	return body, nil
}

func dedupeSorted(in []string) []string {
	seen := make(map[string]bool, len(in))
	out := make([]string, 0, len(in))
	for _, item := range in {
		if seen[item] {
			continue
		}
		seen[item] = true
		out = append(out, item)
	}
	sort.Strings(out)
	return out
}
