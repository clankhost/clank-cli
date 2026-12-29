package api

import "fmt"

// Registry is the team's saved sign-in to an image registry. The password is
// never returned.
type Registry struct {
	ID        string `json:"id"`
	Registry  string `json:"registry"`
	Username  string `json:"username"`
	UpdatedAt string `json:"updated_at"`
}

// ListRegistries returns the registries a team can pull private images from.
func ListRegistries(c *Client, teamID string) ([]Registry, error) {
	registries := []Registry{}
	err := c.get(fmt.Sprintf("/api/teams/%s/registries", teamID), &registries)
	return registries, err
}

// SaveRegistry adds a sign-in, or replaces the one for the same registry.
func SaveRegistry(c *Client, teamID, registry, username, password string) (*Registry, error) {
	var saved Registry
	body := map[string]string{"registry": registry, "username": username, "password": password}
	if err := c.do("PUT", fmt.Sprintf("/api/teams/%s/registries", teamID), body, &saved); err != nil {
		return nil, err
	}
	return &saved, nil
}

// DeleteRegistry removes a sign-in.
func DeleteRegistry(c *Client, teamID, id string) error {
	return c.delete(fmt.Sprintf("/api/teams/%s/registries/%s", teamID, id))
}
