package ciwif

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/westyxdev/nexus-cli/internal/api"
	"github.com/westyxdev/nexus-cli/internal/clierror"
)

const (
	syntheticServiceID = "wif-service"
	configsPathPrefix  = "/v1/configs/"
)

// ServiceClient talks directly to a single service's Data API (<service-url>/v1/...)
// using a short-lived WIF session Bearer token, satisfying the CLI resource seams.
type ServiceClient struct {
	baseURL      string
	serviceName  string
	serviceKind  string
	sessionToken string
	apiKey       string
	sdkHeader    string
	hc           *http.Client
}

// SetVersion configures the X-Nexus-SDK header reported to Nexus service telemetry.
func (c *ServiceClient) SetVersion(version string) {
	c.sdkHeader = api.FormatSDKHeader(version)
}

// NewServiceClient creates a WIF-authenticated Service Data API client.
func NewServiceClient(serviceURL string, res ExchangeResult, hc *http.Client) *ServiceClient {
	base := strings.TrimRight(strings.TrimSpace(serviceURL), "/")
	name := base
	if u, err := url.Parse(base); err == nil && u.Host != "" {
		name = u.Host
	}
	if hc == nil {
		hc = &http.Client{Timeout: 30 * time.Second}
	}
	return &ServiceClient{
		baseURL:      base,
		serviceName:  name,
		serviceKind:  res.ServiceKind,
		sessionToken: res.SessionToken,
		hc:           hc,
	}
}

// NewAPIKeyServiceClient creates a Service Data API client authenticated with a static X-Nexus-API-Key
// (fallback for CI/CD pipelines on projects without the Security add-on).
func NewAPIKeyServiceClient(serviceURL, apiKey string, hc *http.Client) *ServiceClient {
	base := strings.TrimRight(strings.TrimSpace(serviceURL), "/")
	name := base
	if u, err := url.Parse(base); err == nil && u.Host != "" {
		name = u.Host
	}
	if hc == nil {
		hc = &http.Client{Timeout: 30 * time.Second}
	}
	return &ServiceClient{
		baseURL:     base,
		serviceName: name,
		apiKey:      strings.TrimSpace(apiKey),
		hc:          hc,
	}
}

func (c *ServiceClient) syntheticService() api.Service {
	return api.Service{
		ID:   syntheticServiceID,
		Name: c.serviceName,
		Kind: c.serviceKind,
	}
}

func (c *ServiceClient) ListServices(_ context.Context, _, _ string) ([]api.Service, error) {
	return []api.Service{c.syntheticService()}, nil
}

func (c *ServiceClient) GetService(_ context.Context, idOrName, _, _ string) (api.Service, error) {
	if idOrName != "" && idOrName != syntheticServiceID && idOrName != c.serviceName {
		return api.Service{}, clierror.ErrUsage(fmt.Sprintf("in CI/CD WIF mode, target service is fixed by WESTYX_SERVICE_URL (%s); omit --service or pass %q", c.serviceName, c.serviceName))
	}
	return c.syntheticService(), nil
}

func (c *ServiceClient) do(ctx context.Context, method, path string, payload any) (*http.Response, []byte, error) {
	var bodyReader io.Reader
	if payload != nil {
		b, err := json.Marshal(payload)
		if err != nil {
			return nil, nil, err
		}
		bodyReader = bytes.NewReader(b)
	}
	req, err := http.NewRequestWithContext(ctx, method, c.baseURL+path, bodyReader)
	if err != nil {
		return nil, nil, err
	}
	if c.apiKey != "" {
		req.Header.Set("X-Nexus-API-Key", c.apiKey)
	} else {
		req.Header.Set("Authorization", "Bearer "+c.sessionToken)
	}
	req.Header.Set("Accept", "application/json")
	if c.sdkHeader != "" {
		req.Header.Set(api.HeaderSDK, c.sdkHeader)
	}
	if payload != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	resp, err := c.hc.Do(req)
	if err != nil {
		return nil, nil, err
	}
	defer resp.Body.Close() //nolint:errcheck
	raw, err := io.ReadAll(io.LimitReader(resp.Body, maxResponseBytes))
	if err != nil {
		return resp, nil, err
	}
	return resp, raw, nil
}

// GetResource fetches a single resource key directly without listing or downloading other keys.
func (c *ServiceClient) GetResource(ctx context.Context, _, kindPath, key string) (api.Resource, error) {
	resp, raw, err := c.do(ctx, http.MethodGet, "/v1/"+kindPath+"/"+url.PathEscape(key), nil)
	if err != nil {
		return api.Resource{}, err
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return api.Resource{}, mapStatusErr(resp.StatusCode, key, raw)
	}
	switch kindPath {
	case "secrets":
		var detail struct {
			Key    string `json:"key"`
			Value  string `json:"value"`
			Source string `json:"source"`
		}
		if err := json.Unmarshal(raw, &detail); err != nil {
			return api.Resource{}, fmt.Errorf("decode secret %q: %w", key, err)
		}
		return api.Resource{Kind: "secret", Key: key, Value: detail.Value, Source: detail.Source, ServiceID: syntheticServiceID}, nil
	case "configs":
		var detail struct {
			Key    string          `json:"key"`
			Value  json.RawMessage `json:"value"`
			Source string          `json:"source"`
		}
		if err := json.Unmarshal(raw, &detail); err != nil {
			return api.Resource{}, fmt.Errorf("decode config %q: %w", key, err)
		}
		return api.Resource{Kind: "config", Key: key, Value: formatJSONValue(detail.Value), Source: detail.Source, ServiceID: syntheticServiceID}, nil
	case "flags":
		var detail struct {
			Key       string `json:"key"`
			IsEnabled bool   `json:"is_enabled"`
			Source    string `json:"source"`
		}
		if err := json.Unmarshal(raw, &detail); err != nil {
			return api.Resource{}, fmt.Errorf("decode flag %q: %w", key, err)
		}
		enabled := detail.IsEnabled
		return api.Resource{Kind: "flag", Key: key, IsEnabled: &enabled, Value: fmt.Sprintf("%t", enabled), Source: detail.Source, ServiceID: syntheticServiceID}, nil
	default:
		return api.Resource{}, fmt.Errorf("unsupported resource kind %q", kindPath)
	}
}

func (c *ServiceClient) ListResources(ctx context.Context, _, kindPath string) ([]api.Resource, error) {
	resp, raw, err := c.do(ctx, http.MethodGet, "/v1/"+kindPath, nil)
	if err != nil {
		return nil, err
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, mapStatusErr(resp.StatusCode, kindPath, raw)
	}
	switch kindPath {
	case "secrets":
		return c.listSecretsWithValues(ctx, raw)
	case "configs":
		return c.listConfigsWithValues(ctx, raw)
	case "flags":
		return parseFlagResources(raw)
	default:
		return nil, fmt.Errorf("unsupported resource kind %q", kindPath)
	}
}

type secretListItem struct {
	Key    string `json:"key"`
	Source string `json:"source"`
}

func decodeSecretList(listRaw []byte) ([]secretListItem, error) {
	trimmed := bytes.TrimSpace(listRaw)
	if len(trimmed) > 0 && trimmed[0] == '{' {
		var env struct {
			Secrets []secretListItem `json:"secrets"`
		}
		if err := json.Unmarshal(trimmed, &env); err != nil {
			return nil, err
		}
		return env.Secrets, nil
	}
	var items []secretListItem
	if err := json.Unmarshal(trimmed, &items); err != nil {
		return nil, err
	}
	return items, nil
}

func (c *ServiceClient) listSecretsWithValues(ctx context.Context, listRaw []byte) ([]api.Resource, error) {
	meta, err := decodeSecretList(listRaw)
	if err != nil {
		return nil, fmt.Errorf("decode secrets list: %w", err)
	}
	out := make([]api.Resource, 0, len(meta))
	for _, m := range meta {
		r := api.Resource{
			Kind:      "secret",
			Key:       m.Key,
			Source:    m.Source,
			ServiceID: syntheticServiceID,
		}
		gResp, gRaw, gErr := c.do(ctx, http.MethodGet, "/v1/secrets/"+url.PathEscape(m.Key), nil)
		if gErr != nil {
			return nil, fmt.Errorf("fetch secret %q: %w", m.Key, gErr)
		}
		if gResp.StatusCode == http.StatusNotFound {
			r.NotSet = true
		} else if gResp.StatusCode < 200 || gResp.StatusCode >= 300 {
			return nil, mapStatusErr(gResp.StatusCode, m.Key, gRaw)
		} else {
			var detail struct {
				Value string `json:"value"`
			}
			if err := json.Unmarshal(gRaw, &detail); err != nil {
				return nil, fmt.Errorf("decode secret %q: %w", m.Key, err)
			}
			r.Value = detail.Value
		}
		out = append(out, r)
	}
	return out, nil
}

func (c *ServiceClient) listConfigsWithValues(ctx context.Context, listRaw []byte) ([]api.Resource, error) {
	var meta []struct {
		Key    string          `json:"key"`
		Value  json.RawMessage `json:"value"`
		Source string          `json:"source"`
	}
	if err := json.Unmarshal(listRaw, &meta); err != nil {
		return nil, fmt.Errorf("decode configs list: %w", err)
	}
	out := make([]api.Resource, 0, len(meta))
	for _, m := range meta {
		r := api.Resource{
			Kind:      "config",
			Key:       m.Key,
			Source:    m.Source,
			ServiceID: syntheticServiceID,
		}
		if len(m.Value) > 0 {
			r.Value = formatJSONValue(m.Value)
		} else {
			gResp, gRaw, gErr := c.do(ctx, http.MethodGet, configsPathPrefix+url.PathEscape(m.Key), nil)
			if gErr != nil {
				return nil, fmt.Errorf("fetch config %q: %w", m.Key, gErr)
			}
			if gResp.StatusCode < 200 || gResp.StatusCode >= 300 {
				return nil, mapStatusErr(gResp.StatusCode, m.Key, gRaw)
			}
			var detail struct {
				Value json.RawMessage `json:"value"`
			}
			if err := json.Unmarshal(gRaw, &detail); err != nil {
				return nil, fmt.Errorf("decode config %q: %w", m.Key, err)
			}
			r.Value = formatJSONValue(detail.Value)
		}
		out = append(out, r)
	}
	return out, nil
}

func parseFlagResources(raw []byte) ([]api.Resource, error) {
	var flags []struct {
		Key       string `json:"key"`
		IsEnabled bool   `json:"is_enabled"`
		Source    string `json:"source"`
	}
	if err := json.Unmarshal(raw, &flags); err != nil {
		return nil, fmt.Errorf("decode flags list: %w", err)
	}
	out := make([]api.Resource, 0, len(flags))
	for _, f := range flags {
		enabled := f.IsEnabled
		out = append(out, api.Resource{
			Kind:      "flag",
			Key:       f.Key,
			IsEnabled: &enabled,
			Value:     fmt.Sprintf("%t", f.IsEnabled),
			Source:    f.Source,
			ServiceID: syntheticServiceID,
		})
	}
	return out, nil
}

func formatJSONValue(raw json.RawMessage) string {
	var s string
	if err := json.Unmarshal(raw, &s); err == nil {
		return s
	}
	return strings.TrimSpace(string(raw))
}

func (c *ServiceClient) CreateSecret(ctx context.Context, _, key, value string) error {
	return c.CreateSecretWithOptions(ctx, "", key, value, "", nil)
}

func (c *ServiceClient) CreateSecretWithType(ctx context.Context, _, key, value, secretType string) error {
	return c.CreateSecretWithOptions(ctx, "", key, value, secretType, nil)
}

func (c *ServiceClient) CreateSecretWithOptions(ctx context.Context, _, key, value, secretType string, metadata map[string]any) error {
	body := map[string]any{"key": key, "value": value}
	if secretType != "" {
		body["type"] = secretType
	}
	if len(metadata) > 0 {
		body["metadata"] = metadata
	}
	resp, raw, err := c.do(ctx, http.MethodPost, "/v1/secrets", body)
	if err != nil {
		return err
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return mapStatusErr(resp.StatusCode, key, raw)
	}
	return nil
}

func (c *ServiceClient) CreateConfig(ctx context.Context, serviceID, key, value string) error {
	b, err := json.Marshal(value)
	if err != nil {
		return err
	}
	return c.UpdateConfigJSON(ctx, serviceID, key, json.RawMessage(b))
}

func (c *ServiceClient) CreateConfigJSON(ctx context.Context, serviceID, key string, value json.RawMessage) error {
	return c.UpdateConfigJSON(ctx, serviceID, key, value)
}

func (c *ServiceClient) UpdateConfig(ctx context.Context, serviceID, key, value string) error {
	return c.CreateConfig(ctx, serviceID, key, value)
}

func (c *ServiceClient) UpdateConfigJSON(ctx context.Context, _, key string, value json.RawMessage) error {
	resp, raw, err := c.do(ctx, http.MethodPut, configsPathPrefix+url.PathEscape(key), map[string]any{"value": value})
	if err != nil {
		return err
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return mapStatusErr(resp.StatusCode, key, raw)
	}
	return nil
}

func (c *ServiceClient) UpsertFlag(ctx context.Context, _, key string, enabled bool) (bool, error) {
	resp, raw, err := c.do(ctx, http.MethodPut, "/v1/flags/"+url.PathEscape(key), map[string]any{"is_enabled": enabled})
	if err != nil {
		return false, err
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return false, mapStatusErr(resp.StatusCode, key, raw)
	}
	return false, nil
}

func (c *ServiceClient) DeleteSecret(ctx context.Context, _, key string, version *int) error {
	if version != nil && *version > 0 {
		return clierror.ErrUsage("deleting a specific secret --version is not supported in CI/CD WIF mode (omit --version to delete all versions, or use an admin session)")
	}
	resp, raw, err := c.do(ctx, http.MethodDelete, "/v1/secrets/"+url.PathEscape(key), nil)
	if err != nil {
		return err
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return mapStatusErr(resp.StatusCode, key, raw)
	}
	return nil
}

func (c *ServiceClient) DeleteConfig(ctx context.Context, _, key string) error {
	resp, raw, err := c.do(ctx, http.MethodDelete, configsPathPrefix+url.PathEscape(key), nil)
	if err != nil {
		return err
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return mapStatusErr(resp.StatusCode, key, raw)
	}
	return nil
}

func (c *ServiceClient) DeleteFlag(ctx context.Context, _, key string) error {
	resp, raw, err := c.do(ctx, http.MethodDelete, "/v1/flags/"+url.PathEscape(key), nil)
	if err != nil {
		return err
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return mapStatusErr(resp.StatusCode, key, raw)
	}
	return nil
}

func mapStatusErr(code int, key string, raw []byte) error {
	msg := extractErrorMessage(raw)
	switch code {
	case http.StatusNotFound:
		return &api.ErrNotFound{Key: key}
	case http.StatusUnauthorized:
		return clierror.ErrAuth(fmt.Sprintf("authentication failed (HTTP 401): %s", msg))
	case http.StatusForbidden:
		if msg == "insufficient_key_scope" {
			return clierror.ErrAuth("permission denied: this WIF trust policy is read-only (set permission_scope=write to allow mutations)")
		}
		return clierror.ErrAuth(fmt.Sprintf("permission denied (HTTP 403): %s", msg))
	default:
		return fmt.Errorf("HTTP %d: %s", code, msg)
	}
}
