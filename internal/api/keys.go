package api

import (
	"fmt"
	"strings"
)

// AccessKey is a key that signs in to the API. A limited key covers one project.
type AccessKey struct {
	ID          string  `json:"id"`
	Name        string  `json:"name"`
	KeyPrefix   string  `json:"key_prefix"`
	AccessLevel string  `json:"access_level"` // full, deploy or read
	ProjectID   *string `json:"project_id"`
	ProjectName *string `json:"project_name"`
	ExpiresAt   *string `json:"expires_at"`
	LastUsedAt  *string `json:"last_used_at"`
	CreatedAt   string  `json:"created_at"`
	// Key is only returned when the key is created.
	Key string `json:"key,omitempty"`
}

// CreateAccessKeyRequest creates a full key when ProjectID is empty.
type CreateAccessKeyRequest struct {
	Name           string `json:"name"`
	ProjectID      string `json:"project_id,omitempty"`
	AccessLevel    string `json:"access_level,omitempty"`
	ExpiresInHours int    `json:"expires_in_hours,omitempty"`
}

// IsAccessKey tells access keys (clank_ full, clankp_ limited) from session tokens.
func IsAccessKey(token string) bool {
	return strings.HasPrefix(token, "clank_") || strings.HasPrefix(token, "clankp_")
}

// ListAccessKeys returns the signed-in user's keys.
func ListAccessKeys(c *Client) ([]AccessKey, error) {
	keys := []AccessKey{}
	err := c.get("/api/auth/api-keys", &keys)
	return keys, err
}

// CreateAccessKey creates a key. The key itself is only in this response.
func CreateAccessKey(c *Client, req CreateAccessKeyRequest) (*AccessKey, error) {
	var key AccessKey
	if err := c.post("/api/auth/api-keys", req, &key); err != nil {
		return nil, err
	}
	return &key, nil
}

// RevokeAccessKey stops a key from working.
func RevokeAccessKey(c *Client, id string) error {
	return c.delete(fmt.Sprintf("/api/auth/api-keys/%s", id))
}
