package cmd

import (
	"fmt"

	"github.com/clankhost/clank-cli/internal/api"
	"github.com/clankhost/clank-cli/internal/output"
	"github.com/spf13/cobra"
)

func formatHealthState(state string) string {
	switch state {
	case "healthy":
		return output.Color("32", "healthy")
	case "degraded":
		return output.Color("31", "degraded")
	case "not_applicable":
		return "n/a"
	case "", "unknown":
		return "unknown"
	default:
		return state
	}
}

var statusCmd = &cobra.Command{
	Use:   "status [service-id]",
	Short: "Show operational status overview",
	Long: `Show a dashboard-style overview of services and their status.

Use --project to see all services in a project at a glance, or pass a
service ID for a detailed single-service view including endpoints and
recent deployments.`,
	Args: cobra.MaximumNArgs(1),
	RunE: runStatus,
}

func runStatus(cmd *cobra.Command, args []string) error {
	projectID, _ := cmd.Flags().GetString("project")

	if len(args) == 1 {
		client := newClient()
		serviceID, err := resolveServiceID(client, args[0])
		if err != nil {
			return err
		}
		return runServiceStatus(client, serviceID)
	}

	if projectID == "" {
		return fmt.Errorf("provide a service-id or use --project <id>")
	}

	client := newClient()
	projectID, err := resolveProjectID(client, projectID)
	if err != nil {
		return err
	}
	return runProjectStatus(client, projectID)
}

func runProjectStatus(client *api.Client, projectID string) error {
	services, err := api.ListServices(client, projectID)
	if err != nil {
		return err
	}

	if output.IsJSON() {
		return output.JSON(services)
	}

	if len(services) == 0 {
		fmt.Println("No services found.")
		return nil
	}

	headers := []string{"SERVICE", "APP", "ROUTED", "PUBLIC", "DEPLOYMENT", "UPDATED"}
	rows := make([][]string, len(services))
	for i, s := range services {
		app := "unknown"
		routed := "n/a"
		public := "n/a"
		if s.HealthSummary != nil {
			app = s.HealthSummary.App
			routed = s.HealthSummary.Routed
			public = s.HealthSummary.Public
		}

		deployment := "-"
		if s.CurrentDeploymentID != nil {
			status := "unknown"
			if s.LatestDeploymentStatus != nil {
				status = *s.LatestDeploymentStatus
			}
			deployment = fmt.Sprintf("%s (%s)", output.ShortID(*s.CurrentDeploymentID), output.StatusColor(status))
		} else if s.LatestDeploymentStatus != nil {
			deployment = output.StatusColor(*s.LatestDeploymentStatus)
		}

		rows[i] = []string{
			s.Name,
			formatHealthState(app),
			formatHealthState(routed),
			formatHealthState(public),
			deployment,
			output.TimeSince(s.UpdatedAt),
		}
	}
	output.Table(headers, rows)
	return nil
}

// serviceStatus is the -o json shape of `clank status <service>`.
type serviceStatus struct {
	*api.Service
	URL         string           `json:"url"`
	Endpoints   []api.Endpoint   `json:"endpoints"`
	Deployments []api.Deployment `json:"recent_deployments"`
}

func runServiceStatus(client *api.Client, serviceID string) error {
	s, err := api.GetService(client, serviceID)
	if err != nil {
		return err
	}

	if output.IsJSON() {
		endpoints, err := api.ListEndpoints(client, serviceID)
		if err != nil {
			return err
		}
		deployments, err := api.ListDeployments(client, serviceID)
		if err != nil {
			return err
		}
		return output.JSON(serviceStatus{
			Service:     s,
			URL:         pickEndpointURL(endpoints),
			Endpoints:   endpoints,
			Deployments: deployments[:min(5, len(deployments))],
		})
	}

	// Header
	status := "no deployment"
	if s.LatestDeploymentStatus != nil {
		status = *s.LatestDeploymentStatus
	}

	runtimeInfo := ""
	if s.RuntimeState != nil {
		runtimeInfo = s.RuntimeState.ContainerStatus
		if s.RuntimeState.IsHealthy != nil {
			if *s.RuntimeState.IsHealthy {
				runtimeInfo += ", healthy"
			} else {
				runtimeInfo += ", unhealthy"
			}
		}
	}

	fmt.Printf("Service:    %s\n", s.Name)
	if runtimeInfo != "" {
		fmt.Printf("Deployment: %s (%s)\n", output.StatusColor(status), runtimeInfo)
	} else {
		fmt.Printf("Deployment: %s\n", output.StatusColor(status))
	}

	if s.CurrentDeploymentID != nil {
		fmt.Printf("Current ID:  %s (%s)\n", output.ShortID(*s.CurrentDeploymentID), output.TimeSince(s.UpdatedAt))
	} else {
		fmt.Printf("Current ID:  none\n")
	}
	if s.HealthSummary != nil {
		fmt.Printf("App Healthy: %s\n", formatHealthState(s.HealthSummary.App))
		fmt.Printf("Routed:      %s\n", formatHealthState(s.HealthSummary.Routed))
		fmt.Printf("Public OK:   %s\n", formatHealthState(s.HealthSummary.Public))
	}

	fmt.Printf("Branch:     %s\n", s.Branch)
	fmt.Printf("Port:       %d\n", s.Port)

	// Endpoints
	endpoints, err := api.ListEndpoints(client, serviceID)
	if err == nil && len(endpoints) > 0 {
		fmt.Println("Endpoints:")
		for _, ep := range endpoints {
			url := "-"
			if ep.URL != nil {
				url = *ep.URL
			}
			provider := ep.Provider
			if ep.ProviderDisplay != nil {
				provider = *ep.ProviderDisplay
			}
			marker := "  "
			if ep.IsPrimary {
				marker = "* "
			}
			fmt.Printf("  %s%s (%s)\n", marker, url, provider)
		}
	}

	// Recent deployments
	deployments, err := api.ListDeployments(client, serviceID)
	if err == nil && len(deployments) > 0 {
		fmt.Println("Recent:")
		limit := 5
		if len(deployments) < limit {
			limit = len(deployments)
		}
		headers := []string{"ID", "STATUS", "TRIGGERED BY", "WHEN"}
		rows := make([][]string, limit)
		for i := 0; i < limit; i++ {
			d := deployments[i]
			rows[i] = []string{
				output.ShortID(d.ID),
				output.StatusColor(d.Status),
				d.TriggeredBy,
				output.TimeSince(d.CreatedAt),
			}
		}
		output.Table(headers, rows)
	}

	return nil
}

func init() {
	statusCmd.Flags().String("project", "", "project ID, slug, or name for project-level overview")
	rootCmd.AddCommand(statusCmd)
}
