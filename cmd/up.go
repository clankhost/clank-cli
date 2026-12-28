package cmd

import (
	"fmt"
	"os"
	"strings"

	"github.com/clankhost/clank-cli/internal/api"
	"github.com/clankhost/clank-cli/internal/output"
	toml "github.com/pelletier/go-toml/v2"
	"github.com/spf13/cobra"
)

const maxStackBlueprintBytes = 128 * 1024 // 128 KiB

var upCmd = &cobra.Command{
	Use:   "up [project]",
	Short: "Sync a multi-service clank.toml stack blueprint to a project",
	Long: `Parse a local multi-service clank.toml file ([[databases]] and [[services]])
and synchronize it with a Clank project.

Use --dry-run to preview the Terraform-like plan without mutating resources.
Use --deploy to enqueue deployments (databases first, then app services).
If [project] is omitted, clank up falls back to [project].name in clank.toml.`,
	Example: `  clank up my-app --dry-run
  clank up my-app -f ./clank.toml --deploy
  clank up my-app --server <server-id> --deploy -o json`,
	Args: cobra.MaximumNArgs(1),
	RunE: runUp,
}

func runUp(cmd *cobra.Command, args []string) error {
	filePath, _ := cmd.Flags().GetString("file")
	serverIDFlag, _ := cmd.Flags().GetString("server")
	dryRun, _ := cmd.Flags().GetBool("dry-run")
	deploy, _ := cmd.Flags().GetBool("deploy")

	if dryRun && deploy {
		return fmt.Errorf("--dry-run and --deploy cannot be used together")
	}

	rawBytes, err := os.ReadFile(filePath)
	if err != nil {
		return fmt.Errorf("reading %s: %w", filePath, err)
	}
	if len(rawBytes) == 0 {
		return fmt.Errorf("%s is empty", filePath)
	}
	if len(rawBytes) > maxStackBlueprintBytes {
		return fmt.Errorf("%s exceeds maximum size of %d bytes", filePath, maxStackBlueprintBytes)
	}
	tomlContent := string(rawBytes)

	projectRef := ""
	if len(args) > 0 {
		projectRef = strings.TrimSpace(args[0])
	} else {
		projectRef = extractProjectNameFromTOML(tomlContent)
	}
	if projectRef == "" {
		return fmt.Errorf("project is required (pass `clank up <project>` or set [project].name in %s)", filePath)
	}

	client := newClient()
	projectID, err := resolveProjectID(client, projectRef)
	if err != nil {
		return err
	}

	var serverID *string
	if strings.TrimSpace(serverIDFlag) != "" {
		resolved, err := resolveServerID(client, serverIDFlag)
		if err != nil {
			return err
		}
		serverID = &resolved
	}

	resp, err := api.SyncProjectStack(client, projectID, api.StackSyncRequest{
		TomlContent: tomlContent,
		ServerID:    serverID,
		DryRun:      dryRun,
		Deploy:      deploy,
	})
	if err != nil {
		return err
	}

	if output.IsJSON() {
		return output.JSON(resp)
	}

	printStackSyncResult(resp)
	return nil
}

// extractProjectNameFromTOML returns [project].name, or "" when it is absent or
// the file is invalid (the API reports syntax errors with line numbers).
func extractProjectNameFromTOML(content string) string {
	var doc struct {
		Project struct {
			Name string `toml:"name"`
		} `toml:"project"`
	}
	if err := toml.Unmarshal([]byte(content), &doc); err != nil {
		return ""
	}
	return strings.TrimSpace(doc.Project.Name)
}

func formatStackAction(action string) string {
	switch action {
	case "create":
		return output.Color("32", "+ create")
	case "update":
		return output.Color("33", "~ update")
	case "unchanged":
		return output.Color("90", "= unchanged")
	default:
		return action
	}
}

func printStackSyncResult(resp *api.StackSyncResponse) {
	mode := "Apply"
	if resp.DryRun {
		mode = "Plan (dry-run)"
	}
	fmt.Printf("Stack Sync: %s\n", mode)
	fmt.Printf("Project:    %s\n\n", resp.ProjectID)

	headers := []string{"ACTION", "KIND", "NAME", "CHANGES", "SERVICE", "DEPLOYMENT"}
	rows := make([][]string, len(resp.Actions))
	for i, a := range resp.Actions {
		changes := "-"
		if len(a.ChangedFields) > 0 {
			changes = strings.Join(a.ChangedFields, ", ")
		}
		svcID := "-"
		if a.ServiceID != nil && *a.ServiceID != "" {
			svcID = output.ShortID(*a.ServiceID)
		}
		depID := "-"
		if a.DeploymentID != nil && *a.DeploymentID != "" {
			depID = output.ShortID(*a.DeploymentID)
		}
		rows[i] = []string{
			formatStackAction(a.Action),
			a.Kind,
			a.Name,
			changes,
			svcID,
			depID,
		}
	}
	output.Table(headers, rows)
	fmt.Printf("\nSummary: %d create, %d update, %d unchanged, %d deployed\n",
		resp.Summary.Create,
		resp.Summary.Update,
		resp.Summary.Unchanged,
		resp.Summary.Deployed,
	)
}

func init() {
	upCmd.Flags().StringP("file", "f", "clank.toml", "path to clank.toml stack blueprint")
	upCmd.Flags().String("server", "", "target server ID for synced services")
	upCmd.Flags().Bool("dry-run", false, "preview changes without modifying the project")
	upCmd.Flags().Bool("deploy", false, "enqueue deployments after syncing (databases first)")

	rootCmd.AddCommand(upCmd)
}
