// Package client talks to the RSO console gateway: an OAuth2 token obtained
// with a service account, then GraphQL scoped to one tenant.
package client

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"
)

const (
	DefaultEndpoint = "https://gateway.cloud.rso.dev/graphql"
	DefaultTokenURL = "https://auth.theorigamicorporation.com/application/o/token/"
	DefaultClientID = "FdPqdka22aPG9AnWuVMpFhsz7BGsgJCbxTCTkXrg"
	DefaultCluster  = "toc-cluster-prod-o4"
	DefaultRegion   = "BG_CENTRAL_1"
)

// Config is everything needed to reach one tenant.
type Config struct {
	Endpoint string
	TokenURL string
	ClientID string
	Tenant   string
	Region   string
	Cluster  string
	// Either a ready access token, or a service account to exchange for one.
	AccessToken          string
	ServiceAccountName   string
	ServiceAccountSecret string
	UserAgent            string
	HTTPClient           *http.Client
}

type Client struct {
	cfg Config

	mu      sync.Mutex
	token   string
	expires time.Time
}

func New(cfg Config) *Client {
	if cfg.HTTPClient == nil {
		cfg.HTTPClient = &http.Client{Timeout: 60 * time.Second}
	}
	return &Client{cfg: cfg, token: cfg.AccessToken}
}

func (c *Client) Tenant() string  { return c.cfg.Tenant }
func (c *Client) Cluster() string { return c.cfg.Cluster }

// GraphQLError is one entry of a GraphQL `errors` array.
type GraphQLError struct {
	Message    string         `json:"message"`
	Path       []any          `json:"path,omitempty"`
	Extensions map[string]any `json:"extensions,omitempty"`
}

// Error is returned when the gateway answers with GraphQL errors.
type Error struct {
	Errors []GraphQLError
}

func (e *Error) Error() string {
	parts := make([]string, 0, len(e.Errors))
	for _, ge := range e.Errors {
		if code, ok := ge.Extensions["code"].(string); ok && code != "" {
			parts = append(parts, fmt.Sprintf("%s (%s)", ge.Message, code))
		} else {
			parts = append(parts, ge.Message)
		}
	}
	return strings.Join(parts, "; ")
}

// Code returns the first error's extensions.code, e.g. NOT_FOUND or QUOTA_EXCEEDED.
func (e *Error) Code() string {
	for _, ge := range e.Errors {
		if code, ok := ge.Extensions["code"].(string); ok {
			return code
		}
	}
	return ""
}

// IsNotFound reports whether err says the resource no longer exists.
func IsNotFound(err error) bool {
	var ge *Error
	if !errors.As(err, &ge) {
		return false
	}
	if ge.Code() == "NOT_FOUND" {
		return true
	}
	msg := strings.ToLower(ge.Error())
	return strings.Contains(msg, "not found") || strings.Contains(msg, "404")
}

func (c *Client) accessToken(ctx context.Context) (string, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.token != "" && (c.expires.IsZero() || time.Until(c.expires) > 30*time.Second) {
		return c.token, nil
	}
	if c.cfg.ServiceAccountName == "" || c.cfg.ServiceAccountSecret == "" {
		return "", errors.New("no access token and no service account credentials configured")
	}
	form := url.Values{
		"grant_type": {"client_credentials"},
		"client_id":  {c.cfg.ClientID},
		"username":   {c.cfg.ServiceAccountName},
		"password":   {c.cfg.ServiceAccountSecret},
		"scope":      {"profile"},
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.cfg.TokenURL, strings.NewReader(form.Encode()))
	if err != nil {
		return "", err
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	resp, err := c.cfg.HTTPClient.Do(req)
	if err != nil {
		return "", fmt.Errorf("requesting an access token: %w", err)
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if resp.StatusCode != http.StatusOK {
		return "", fmt.Errorf("token endpoint answered %d: %s", resp.StatusCode, truncate(string(body), 300))
	}
	var out struct {
		AccessToken string `json:"access_token"`
		ExpiresIn   int    `json:"expires_in"`
	}
	if err := json.Unmarshal(body, &out); err != nil || out.AccessToken == "" {
		return "", errors.New("token endpoint returned no access_token")
	}
	c.token = out.AccessToken
	if out.ExpiresIn > 0 {
		c.expires = time.Now().Add(time.Duration(out.ExpiresIn) * time.Second)
	} else {
		c.expires = time.Time{}
	}
	return c.token, nil
}

// Do runs one GraphQL operation and decodes `data` into out (which may be nil).
func (c *Client) Do(ctx context.Context, query string, variables map[string]any, out any) error {
	token, err := c.accessToken(ctx)
	if err != nil {
		return err
	}
	payload, err := json.Marshal(map[string]any{"query": query, "variables": variables})
	if err != nil {
		return err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.cfg.Endpoint, bytes.NewReader(payload))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer "+token)
	req.Header.Set("X-Tenant", c.cfg.Tenant)
	if c.cfg.Region != "" {
		req.Header.Set("X-Region", c.cfg.Region)
	}
	if c.cfg.UserAgent != "" {
		req.Header.Set("User-Agent", c.cfg.UserAgent)
	}
	resp, err := c.cfg.HTTPClient.Do(req)
	if err != nil {
		return fmt.Errorf("calling the RSO API: %w", err)
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(io.LimitReader(resp.Body, 16<<20))
	if err != nil {
		return err
	}
	var envelope struct {
		Data   json.RawMessage `json:"data"`
		Errors []GraphQLError  `json:"errors"`
	}
	if err := json.Unmarshal(body, &envelope); err != nil {
		return fmt.Errorf("RSO API answered %d with a non-JSON body: %s", resp.StatusCode, truncate(string(body), 300))
	}
	if len(envelope.Errors) > 0 {
		return &Error{Errors: envelope.Errors}
	}
	if resp.StatusCode >= 400 {
		return fmt.Errorf("RSO API answered %d: %s", resp.StatusCode, truncate(string(body), 300))
	}
	if out == nil || len(envelope.Data) == 0 {
		return nil
	}
	return json.Unmarshal(envelope.Data, out)
}

// TaskProgress mirrors the gateway's TaskProgress type.
type TaskProgress struct {
	TaskID   string  `json:"taskId"`
	Status   string  `json:"status"`
	Progress int     `json:"progress"`
	Message  *string `json:"message"`
	Result   *string `json:"result"`
	Error    *string `json:"error"`
}

// WaitForTask polls a background task until it finishes. A task the gateway no
// longer knows (results expire) is reported as finished without a result.
func (c *Client) WaitForTask(ctx context.Context, taskID string, interval time.Duration) (*TaskProgress, error) {
	const q = `query($id: ID!) { taskProgress(taskId: $id) { taskId status progress message result error } }`
	for {
		var out struct {
			TaskProgress *TaskProgress `json:"taskProgress"`
		}
		if err := c.Do(ctx, q, map[string]any{"id": taskID}, &out); err != nil {
			return nil, err
		}
		if out.TaskProgress == nil {
			return &TaskProgress{TaskID: taskID, Status: "COMPLETED"}, nil
		}
		switch out.TaskProgress.Status {
		case "COMPLETED":
			return out.TaskProgress, nil
		case "FAILED", "CANCELLED":
			msg := "task " + strings.ToLower(out.TaskProgress.Status)
			if out.TaskProgress.Error != nil && *out.TaskProgress.Error != "" {
				msg += ": " + *out.TaskProgress.Error
			}
			return out.TaskProgress, errors.New(msg)
		}
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-time.After(interval):
		}
	}
}

func truncate(s string, n int) string {
	if len(s) <= n {
		return s
	}
	return s[:n] + "..."
}
