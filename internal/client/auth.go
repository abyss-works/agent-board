package client

import (
	"context"
	"encoding/json"
	"net/http"

	"github.com/wsk0715/agent-board/internal/model"
)

// GetAuthSession fetches the current web authentication state without sending
// bearer token or trace headers.
func (c *Client) GetAuthSession(ctx context.Context) (json.RawMessage, error) {
	resp, err := c.send(ctx, http.MethodGet, "/v1/auth/session", nil, nil, false)
	if err != nil {
		return nil, err
	}
	return json.RawMessage(resp.Body), nil
}

// CreateAuthLink issues a one-time web login or invite link for a user actor.
// Empty actor and non-positive ttlSeconds are omitted so the server applies its
// defaults.
func (c *Client) CreateAuthLink(ctx context.Context, actor string, ttlSeconds int) (json.RawMessage, error) {
	body := map[string]any{}
	if actor != "" {
		body["actor"] = actor
	}
	if ttlSeconds > 0 {
		body["ttl_seconds"] = ttlSeconds
	}
	resp, err := c.Request(ctx, http.MethodPost, "/v1/auth/links", body, nil)
	if err != nil {
		return nil, err
	}
	return json.RawMessage(resp.Body), nil
}

// CreateAuthToken directly issues an actor token via POST /v1/auth/tokens
// and returns the token metadata together with its one-time bearer secret.
func (c *Client) CreateAuthToken(ctx context.Context, actor, clientHost string) (model.IssuedToken, error) {
	reqBody := model.IssueTokenRequest{
		Actor:      actor,
		ClientHost: clientHost,
	}
	var out model.IssuedToken
	if err := c.Do(ctx, http.MethodPost, "/v1/auth/tokens", reqBody, &out); err != nil {
		return model.IssuedToken{}, err
	}
	return out, nil
}
