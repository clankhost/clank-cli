package api

// PlanUsage is what the team's plan allows and what it already uses. A nil
// limit means the plan has none.
type PlanUsage struct {
	PlanTier string `json:"plan_tier"`
	Limits   struct {
		MaxProjects *int `json:"max_projects"`
		MaxServices *int `json:"max_services"`
	} `json:"limits"`
	Usage struct {
		Projects int `json:"projects"`
		Services int `json:"services"`
	} `json:"usage"`
}

// GetPlanUsage returns the current team's plan limits and usage.
func GetPlanUsage(c *Client) (*PlanUsage, error) {
	var usage PlanUsage
	if err := c.get("/api/billing", &usage); err != nil {
		return nil, err
	}
	return &usage, nil
}
