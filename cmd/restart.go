package cmd

import (
	"fmt"
	"os"

	"github.com/clankhost/clank-cli/internal/api"
	"github.com/clankhost/clank-cli/internal/output"
	"github.com/spf13/cobra"
)

var restartCmd = &cobra.Command{
	Use:   "restart [service-id]",
	Short: "Restart a service",
	Long: `Restart a service's container. Use --all --project to restart every service
in a project at once.`,
	Args: cobra.MaximumNArgs(1),
	RunE: func(cmd *cobra.Command, args []string) error {
		all, _ := cmd.Flags().GetBool("all")
		if all {
			return runBulkAction(cmd, "restart", api.RestartService)
		}
		if len(args) == 0 {
			return fmt.Errorf("service-id is required (or use --all --project)")
		}
		client := newClient()
		serviceID, err := resolveServiceID(client, args[0])
		if err != nil {
			return err
		}
		resp, err := api.RestartService(client, serviceID)
		if err != nil {
			return err
		}
		if output.IsJSON() {
			return output.JSON(resp)
		}
		fmt.Printf("Service %s\n", resp.Status)
		return nil
	},
}

var stopCmd = &cobra.Command{
	Use:   "stop [service-id]",
	Short: "Stop a service",
	Long: `Stop a service's container. Use --all --project to stop every service
in a project at once.`,
	Args: cobra.MaximumNArgs(1),
	RunE: func(cmd *cobra.Command, args []string) error {
		all, _ := cmd.Flags().GetBool("all")
		if all {
			return runBulkAction(cmd, "stop", api.StopService)
		}
		if len(args) == 0 {
			return fmt.Errorf("service-id is required (or use --all --project)")
		}
		client := newClient()
		serviceID, err := resolveServiceID(client, args[0])
		if err != nil {
			return err
		}
		resp, err := api.StopService(client, serviceID)
		if err != nil {
			return err
		}
		if output.IsJSON() {
			return output.JSON(resp)
		}
		fmt.Printf("Service %s\n", resp.Status)
		return nil
	},
}

var startCmd = &cobra.Command{
	Use:   "start [service-id]",
	Short: "Start a service",
	Long: `Start a service's container. Use --all --project to start every service
in a project at once.`,
	Args: cobra.MaximumNArgs(1),
	RunE: func(cmd *cobra.Command, args []string) error {
		all, _ := cmd.Flags().GetBool("all")
		if all {
			return runBulkAction(cmd, "start", api.StartService)
		}
		if len(args) == 0 {
			return fmt.Errorf("service-id is required (or use --all --project)")
		}
		client := newClient()
		serviceID, err := resolveServiceID(client, args[0])
		if err != nil {
			return err
		}
		resp, err := api.StartService(client, serviceID)
		if err != nil {
			return err
		}
		if output.IsJSON() {
			return output.JSON(resp)
		}
		fmt.Printf("Service %s\n", resp.Status)
		return nil
	},
}

type serviceActionFn func(c *api.Client, serviceID string) (*api.ContainerControlResponse, error)

type bulkActionResult struct {
	ServiceID   string `json:"service_id"`
	ServiceName string `json:"service_name"`
	Status      string `json:"status,omitempty"`
	Error       string `json:"error,omitempty"`
}

func runBulkAction(cmd *cobra.Command, action string, fn serviceActionFn) error {
	projectID, _ := cmd.Flags().GetString("project")
	if projectID == "" {
		return fmt.Errorf("--project is required with --all")
	}

	client := newClient()
	projectID, err := resolveProjectID(client, projectID)
	if err != nil {
		return err
	}
	services, err := api.ListServices(client, projectID)
	if err != nil {
		return err
	}

	// Only act on services that have an active deployment.
	var targets []api.Service
	for _, s := range services {
		if s.CurrentDeploymentID != nil {
			targets = append(targets, s)
		}
	}

	if len(targets) == 0 {
		if output.IsJSON() {
			return output.JSON(map[string]any{
				"action":     action,
				"project_id": projectID,
				"succeeded":  0,
				"total":      0,
				"results":    []bulkActionResult{},
			})
		}
		fmt.Println("No deployed services found in this project.")
		return nil
	}

	results := make([]bulkActionResult, 0, len(targets))
	succeeded := 0
	for _, s := range targets {
		if !output.IsJSON() {
			fmt.Printf("%sing %s... ", action, s.Name)
		}
		resp, err := fn(client, s.ID)
		res := bulkActionResult{
			ServiceID:   s.ID,
			ServiceName: s.Name,
		}
		if err != nil {
			res.Error = err.Error()
			if !output.IsJSON() {
				fmt.Println("failed")
				fmt.Fprintf(os.Stderr, "Error %sing %s: %v\n", action, s.Name, err)
			}
		} else {
			if resp != nil {
				res.Status = resp.Status
			} else {
				res.Status = "ok"
			}
			if !output.IsJSON() {
				fmt.Println("done")
			}
			succeeded++
		}
		results = append(results, res)
	}

	if output.IsJSON() {
		if err := output.JSON(map[string]any{
			"action":     action,
			"project_id": projectID,
			"succeeded":  succeeded,
			"total":      len(targets),
			"results":    results,
		}); err != nil {
			return err
		}
		if succeeded < len(targets) {
			return fmt.Errorf("some services failed")
		}
		return nil
	}

	fmt.Printf("\n%sed %d/%d services.\n", action, succeeded, len(targets))
	if succeeded < len(targets) {
		return fmt.Errorf("some services failed")
	}
	return nil
}

func init() {
	for _, cmd := range []*cobra.Command{restartCmd, stopCmd, startCmd} {
		cmd.Flags().Bool("all", false, "apply to all services in a project")
		cmd.Flags().String("project", "", "project ID (required with --all)")
		rootCmd.AddCommand(cmd)
	}
}
