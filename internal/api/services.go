package api

import (
	"errors"
	"fmt"
	"net/url"
	"time"
)

// RuntimeState represents the live container state of a service.
type RuntimeState struct {
	ContainerStatus string  `json:"container_status"`
	IsHealthy       *bool   `json:"is_healthy"`
	LastCheckedAt   *string `json:"last_checked_at"`
}

// HealthSummary represents layered service health.
type HealthSummary struct {
	App          string  `json:"app"`
	Routed       string  `json:"routed"`
	Public       string  `json:"public"`
	CheckedAt    *string `json:"checked_at"`
	SummaryState string  `json:"summary_state"`
}

// VolumeMount is a named volume that keeps a folder across deployments.
type VolumeMount struct {
	Name      string `json:"name"`
	MountPath string `json:"mount_path"`
}

// Service represents a Clank service.
type Service struct {
	ID                     string         `json:"id"`
	ProjectID              string         `json:"project_id"`
	Name                   string         `json:"name"`
	Slug                   string         `json:"slug"`
	ResourceType           string         `json:"resource_type"`
	RepoURL                string         `json:"repo_url"`
	Image                  *string        `json:"image"`
	Branch                 string         `json:"branch"`
	DockerfilePath         string         `json:"dockerfile_path"`
	Port                   int            `json:"port"`
	HealthCheckPath        string         `json:"health_check_path"`
	HealthCheckTimeoutS    int            `json:"health_check_timeout_s"`
	HealthCheckRetries     int            `json:"health_check_retries"`
	HealthCheckIntervalS   int            `json:"health_check_interval_s"`
	BuildTimeoutS          int            `json:"build_timeout_s"`
	DeployTimeoutS         int            `json:"deploy_timeout_s"`
	CPULimit               float64        `json:"cpu_limit"`
	MemoryLimitMB          int            `json:"memory_limit_mb"`
	VolumeMounts           []VolumeMount  `json:"volume_mounts"`
	Replicas               int            `json:"replicas"`
	CurrentDeploymentID    *string        `json:"current_deployment_id"`
	LatestDeploymentStatus *string        `json:"latest_deployment_status"`
	AutoDeploy             bool           `json:"auto_deploy"`
	ServerID               *string        `json:"server_id"`
	RuntimeState           *RuntimeState  `json:"runtime_state,omitempty"`
	HealthSummary          *HealthSummary `json:"health_summary,omitempty"`
	IntrospectionData      map[string]any `json:"introspection_data,omitempty"`
	CreatedAt              string         `json:"created_at"`
	UpdatedAt              string         `json:"updated_at"`
}

// ListServices returns all services in a project.
func ListServices(c *Client, projectID string) ([]Service, error) {
	var services []Service
	if err := c.get(fmt.Sprintf("/api/services/%s/services", projectID), &services); err != nil {
		return nil, err
	}
	return services, nil
}

// ListAllServices returns services across all projects, optionally filtered by serverID.
// If the control plane does not expose GET /api/services (404/405), it falls back to
// enumerating projects and listing services per project with client-side filtering.
func ListAllServices(c *Client, serverID string) ([]Service, error) {
	path := "/api/services"
	if serverID != "" {
		path += "?server_id=" + url.QueryEscape(serverID)
	}

	var services []Service
	err := c.get(path, &services)
	if err == nil {
		if services == nil {
			services = []Service{}
		}
		return services, nil
	}

	var apiErr *APIError
	if !errors.As(err, &apiErr) || (apiErr.StatusCode != 404 && apiErr.StatusCode != 405) {
		return nil, err
	}

	projects, projErr := ListProjects(c)
	if projErr != nil {
		return nil, projErr
	}

	all := make([]Service, 0)
	for _, p := range projects {
		svcs, svcErr := ListServices(c, p.ID)
		if svcErr != nil {
			return nil, svcErr
		}
		for _, s := range svcs {
			if serverID != "" {
				if s.ServerID == nil || *s.ServerID != serverID {
					continue
				}
			}
			all = append(all, s)
		}
	}
	return all, nil
}

// GetService returns a service by ID.
func GetService(c *Client, id string) (*Service, error) {
	var service Service
	if err := c.get(fmt.Sprintf("/api/services/%s", id), &service); err != nil {
		return nil, err
	}
	return &service, nil
}

// CreateServiceRequest is the body for creating a service.
type CreateServiceRequest struct {
	Name           string `json:"name"`
	ResourceType   string `json:"resource_type,omitempty"`
	RepoURL        string `json:"repo_url,omitempty"`
	Image          string `json:"image,omitempty"`
	Branch         string `json:"branch,omitempty"`
	DockerfilePath string `json:"dockerfile_path,omitempty"`
	Port           int    `json:"port,omitempty"`
	// HealthCheckPath: nil lets the platform decide, "" auto-detects at deploy time.
	HealthCheckPath *string `json:"health_check_path,omitempty"`
	IsPublic        *bool   `json:"is_public,omitempty"`
	ServerID        string  `json:"server_id,omitempty"`
	// UploadSource: the source comes from UploadSource instead of a repo.
	UploadSource bool `json:"upload_source,omitempty"`
}

// UpdateServiceRequest is the body for updating a service.
type UpdateServiceRequest struct {
	Name            *string `json:"name,omitempty"`
	ServerID        *string `json:"server_id,omitempty"`
	Port            *int    `json:"port,omitempty"`
	HealthCheckPath *string `json:"health_check_path,omitempty"`
	DockerfilePath  *string `json:"dockerfile_path,omitempty"`
	Branch          *string `json:"branch,omitempty"`
	AutoDeploy      *bool   `json:"auto_deploy,omitempty"`
	// VolumeMounts replaces the whole list; leave it empty to change nothing.
	VolumeMounts []VolumeMount `json:"volume_mounts,omitempty"`
}

// UpdateService updates a service's configuration.
func UpdateService(c *Client, serviceID string, req UpdateServiceRequest) (*Service, error) {
	var service Service
	if err := c.patch(fmt.Sprintf("/api/services/%s", serviceID), req, &service); err != nil {
		return nil, err
	}
	return &service, nil
}

// CreateService creates a new service in a project.
func CreateService(c *Client, projectID string, req CreateServiceRequest) (*Service, error) {
	var service Service
	if err := c.post(fmt.Sprintf("/api/services/%s/services", projectID), req, &service); err != nil {
		return nil, err
	}
	return &service, nil
}

// DefaultBranch asks the platform for a repository's default branch. It returns
// an error when the platform could not read the repository.
func DefaultBranch(c *Client, repoURL string) (string, error) {
	var resp struct {
		Branch   string `json:"branch"`
		Detected bool   `json:"detected"`
	}
	if err := c.post("/api/github-app/default-branch", map[string]string{"repo_url": repoURL}, &resp); err != nil {
		return "", err
	}
	if !resp.Detected || resp.Branch == "" {
		return "", errors.New("default branch not detected")
	}
	return resp.Branch, nil
}

// DeploymentLogs returns the stored logs of a deployment, oldest first.
func DeploymentLogs(c *Client, deploymentID string) ([]string, error) {
	var resp struct {
		Lines []string `json:"lines"`
	}
	if err := c.get(fmt.Sprintf("/api/deployments/%s/logs", deploymentID), &resp); err != nil {
		return nil, err
	}
	return resp.Lines, nil
}

// DeleteService deletes a service by ID.
func DeleteService(c *Client, id string) error {
	return c.delete(fmt.Sprintf("/api/services/%s", id))
}

// DeployRequest is the optional body for POST /api/services/{id}/deploy.
type DeployRequest struct {
	ImageTag string `json:"image_tag,omitempty"`
	Image    string `json:"image,omitempty"`
	Force    bool   `json:"force,omitempty"`
}

// TriggerDeployWithOptions triggers a deployment with optional overrides.
func TriggerDeployWithOptions(c *Client, serviceID string, req DeployRequest) (*Deployment, error) {
	var deployment Deployment
	if err := c.post(fmt.Sprintf("/api/services/%s/deploy", serviceID), req, &deployment); err != nil {
		return nil, err
	}
	return &deployment, nil
}

// RollbackRequest is the body for POST /api/services/{id}/rollback.
type RollbackRequest struct {
	TargetDeploymentID string `json:"target_deployment_id"`
}

// TriggerRollback triggers a rollback to a specific deployment.
func TriggerRollback(c *Client, serviceID, targetDeploymentID string) (*Deployment, error) {
	var deployment Deployment
	body := RollbackRequest{TargetDeploymentID: targetDeploymentID}
	if err := c.post(fmt.Sprintf("/api/services/%s/rollback", serviceID), body, &deployment); err != nil {
		return nil, err
	}
	return &deployment, nil
}

// Domain represents a service domain.
type Domain struct {
	ID                string  `json:"id"`
	ServiceID         string  `json:"service_id"`
	Domain            string  `json:"domain"`
	IsPrimary         bool    `json:"is_primary"`
	IsGenerated       bool    `json:"is_generated"`
	Status            string  `json:"status"`
	VerificationToken *string `json:"verification_token"`
	TxtRecord         *string `json:"txt_record"`
	ErrorMessage      *string `json:"error_message"`
	CreatedAt         string  `json:"created_at"`
}

// ListDomains returns all domains for a service.
func ListDomains(c *Client, serviceID string) ([]Domain, error) {
	var domains []Domain
	if err := c.get(fmt.Sprintf("/api/services/%s/domains", serviceID), &domains); err != nil {
		return nil, err
	}
	return domains, nil
}

// AddDomainRequest is the body for adding a custom domain.
type AddDomainRequest struct {
	Domain    string `json:"domain"`
	IsPrimary bool   `json:"is_primary,omitempty"`
}

// AddDomain adds a custom domain to a service.
func AddDomain(c *Client, serviceID string, req AddDomainRequest) (*Domain, error) {
	var domain Domain
	if err := c.post(fmt.Sprintf("/api/services/%s/domains", serviceID), req, &domain); err != nil {
		return nil, err
	}
	return &domain, nil
}

// RemoveDomain deletes a domain.
func RemoveDomain(c *Client, domainID string) error {
	return c.delete(fmt.Sprintf("/api/services/domains/%s", domainID))
}

// RecheckDomain triggers DNS re-verification for a domain.
func RecheckDomain(c *Client, domainID string) (*Domain, error) {
	var domain Domain
	if err := c.post(fmt.Sprintf("/api/services/domains/%s/recheck", domainID), nil, &domain); err != nil {
		return nil, err
	}
	return &domain, nil
}

// ContainerControlResponse is the response from restart/stop/start.
type ContainerControlResponse struct {
	Status string `json:"status"`
}

// RestartService restarts a service's container.
func RestartService(c *Client, serviceID string) (*ContainerControlResponse, error) {
	var resp ContainerControlResponse
	if err := c.post(fmt.Sprintf("/api/services/%s/restart", serviceID), nil, &resp); err != nil {
		return nil, err
	}
	return &resp, nil
}

// RestartServiceDeployment recreates a service container with fresh env/config (no rebuild)
// and returns the created deployment.
func RestartServiceDeployment(c *Client, serviceID string) (*Deployment, error) {
	var dep Deployment
	if err := c.post(fmt.Sprintf("/api/services/%s/restart", serviceID), nil, &dep); err != nil {
		return nil, err
	}
	return &dep, nil
}

// StopService stops a service's container.
func StopService(c *Client, serviceID string) (*ContainerControlResponse, error) {
	var resp ContainerControlResponse
	if err := c.post(fmt.Sprintf("/api/services/%s/stop", serviceID), nil, &resp); err != nil {
		return nil, err
	}
	return &resp, nil
}

// StartService starts a service's container.
func StartService(c *Client, serviceID string) (*ContainerControlResponse, error) {
	var resp ContainerControlResponse
	if err := c.post(fmt.Sprintf("/api/services/%s/start", serviceID), nil, &resp); err != nil {
		return nil, err
	}
	return &resp, nil
}

// UpdateResourcesRequest is the body for updating service resource limits.
type UpdateResourcesRequest struct {
	CPULimit      *float64 `json:"cpu_limit,omitempty"`
	MemoryLimitMB *int     `json:"memory_limit_mb,omitempty"`
}

// UpdateServiceResources updates CPU/memory limits for a service.
func UpdateServiceResources(c *Client, serviceID string, req UpdateResourcesRequest) (*Service, error) {
	var service Service
	if err := c.patch(fmt.Sprintf("/api/services/%s", serviceID), req, &service); err != nil {
		return nil, err
	}
	return &service, nil
}

// ExecRequest is the body for POST /api/services/{id}/exec.
type ExecRequest struct {
	Command        any `json:"command"`
	TimeoutSeconds int `json:"timeout_seconds,omitempty"`
}

// ExecResponse is the response from POST /api/services/{id}/exec.
type ExecResponse struct {
	ExitCode   int    `json:"exit_code"`
	Stdout     string `json:"stdout"`
	Stderr     string `json:"stderr"`
	Truncated  bool   `json:"truncated"`
	DurationMS int    `json:"duration_ms"`
}

// ExecService executes a command inside a service's active container.
func ExecService(c *Client, serviceID string, req ExecRequest) (*ExecResponse, error) {
	execClient := c
	if req.TimeoutSeconds > 0 && c.HTTPClient != nil {
		needed := time.Duration(req.TimeoutSeconds+15) * time.Second
		if c.HTTPClient.Timeout > 0 && c.HTTPClient.Timeout < needed {
			httpCopy := *c.HTTPClient
			httpCopy.Timeout = needed
			clientCopy := *c
			clientCopy.HTTPClient = &httpCopy
			execClient = &clientCopy
		}
	}

	var resp ExecResponse
	if err := execClient.post(fmt.Sprintf("/api/services/%s/exec", serviceID), req, &resp); err != nil {
		return nil, err
	}
	return &resp, nil
}
