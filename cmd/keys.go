package cmd

import (
	"fmt"
	"os"
	"strconv"
	"strings"

	"github.com/clankhost/clank-cli/internal/api"
	"github.com/clankhost/clank-cli/internal/output"
	"github.com/spf13/cobra"
)

var keysCmd = &cobra.Command{
	Use:   "keys",
	Short: "Manage access keys for coding agents and CI",
}

var keysCreateCmd = &cobra.Command{
	Use:   "create [name]",
	Short: "Create an access key",
	Long: `Create an access key and print it once.

With --project the key covers that project only and expires (after 30 days
unless you set --expires). Give one of these to a coding agent.

  --level deploy  create, change and deploy services and set variables (default)
  --level read    see services, deployments, logs and metrics

Neither level can delete projects or services, reveal secret values, run
commands in containers, or change domains, servers or team settings.

--full creates a key that can do everything you can. It does not expire unless
you set --expires.`,
	Example: `  clank keys create --project shop
  clank keys create "claude laptop" --project shop --level read --expires 7d
  clank keys create backup-script --full --expires 90d`,
	Args: cobra.MaximumNArgs(1),
	RunE: func(cmd *cobra.Command, args []string) error {
		project, _ := cmd.Flags().GetString("project")
		level, _ := cmd.Flags().GetString("level")
		expires, _ := cmd.Flags().GetString("expires")
		full, _ := cmd.Flags().GetBool("full")

		if full == (project != "") {
			return fmt.Errorf("pass --project for a key limited to one project, or --full for a key that can do everything you can")
		}
		if full && cmd.Flags().Changed("level") {
			return fmt.Errorf("--level only applies to keys with --project")
		}
		if !full && level != "deploy" && level != "read" {
			return fmt.Errorf("--level must be deploy or read")
		}
		hours, err := parseExpiry(expires)
		if err != nil {
			return err
		}

		client := newClient()
		req := api.CreateAccessKeyRequest{Name: "Full access", ExpiresInHours: hours}
		if !full {
			if req.ProjectID, err = resolveProjectID(client, project); err != nil {
				return err
			}
			req.AccessLevel = level
			req.Name = "Agent for " + project
		}
		if len(args) > 0 {
			req.Name = args[0]
		}
		key, err := api.CreateAccessKey(client, req)
		if err != nil {
			return err
		}
		if output.IsJSON() {
			return output.JSON(key)
		}
		fmt.Println(key.Key)
		fmt.Fprintf(os.Stderr, "\nThis key is only shown once. %s\nTo use it, set CLANK_TOKEN to the key.\n", describeKey(key))
		return nil
	},
}

var keysListCmd = &cobra.Command{
	Use:   "list",
	Short: "List your access keys",
	RunE: func(cmd *cobra.Command, args []string) error {
		keys, err := api.ListAccessKeys(newClient())
		if err != nil {
			return err
		}
		if output.IsJSON() {
			return output.JSON(keys)
		}
		if len(keys) == 0 {
			fmt.Println("No access keys.")
			return nil
		}
		rows := make([][]string, len(keys))
		for i, k := range keys {
			project, expires, used := "all", "never", "never"
			if k.ProjectName != nil {
				project = *k.ProjectName
			} else if k.AccessLevel != "full" {
				project = "deleted"
			}
			if k.ExpiresAt != nil {
				expires = output.TimeUntil(*k.ExpiresAt)
			}
			if k.LastUsedAt != nil {
				used = output.TimeSince(*k.LastUsedAt)
			}
			rows[i] = []string{output.ShortID(k.ID), k.Name, project, k.AccessLevel, expires, used}
		}
		output.Table([]string{"ID", "NAME", "PROJECT", "ACCESS", "EXPIRES", "LAST USED"}, rows)
		return nil
	},
}

var keysRevokeCmd = &cobra.Command{
	Use:   "revoke <id>",
	Short: "Stop an access key from working",
	Args:  cobra.ExactArgs(1),
	RunE: func(cmd *cobra.Command, args []string) error {
		if strings.TrimSpace(args[0]) == "" {
			return fmt.Errorf("access key ID is required")
		}
		client := newClient()
		keys, err := api.ListAccessKeys(client)
		if err != nil {
			return err
		}
		var match []api.AccessKey
		for _, k := range keys {
			if strings.HasPrefix(k.ID, args[0]) || k.Name == args[0] {
				match = append(match, k)
			}
		}
		if len(match) == 0 {
			return fmt.Errorf("no access key matches %q", args[0])
		}
		if len(match) > 1 {
			return fmt.Errorf("%d access keys match %q; use the ID from 'clank keys list'", len(match), args[0])
		}
		if err := api.RevokeAccessKey(client, match[0].ID); err != nil {
			return err
		}
		if output.IsJSON() {
			return output.JSON(map[string]string{"id": match[0].ID, "status": "revoked"})
		}
		fmt.Printf("Revoked %s\n", match[0].Name)
		return nil
	},
}

// parseExpiry reads "12h" or "30d" as hours. Empty means the default.
func parseExpiry(s string) (int, error) {
	if s == "" {
		return 0, nil
	}
	hoursPer := map[byte]int{'h': 1, 'd': 24}[s[len(s)-1]]
	n, err := strconv.Atoi(s[:len(s)-1])
	if err != nil || hoursPer == 0 || n < 1 || n > 366*24/hoursPer {
		return 0, fmt.Errorf("--expires must be a number of hours or days up to a year, such as 12h or 30d")
	}
	return n * hoursPer, nil
}

func describeKey(k *api.AccessKey) string {
	what := "It can do everything you can"
	if k.ProjectName != nil {
		what = fmt.Sprintf("It can deploy to %s", *k.ProjectName)
		if k.AccessLevel == "read" {
			what = fmt.Sprintf("It can view %s", *k.ProjectName)
		}
	}
	if k.ExpiresAt == nil {
		return what + " and does not expire."
	}
	return fmt.Sprintf("%s and expires %s.", what, output.TimeUntil(*k.ExpiresAt))
}

func init() {
	keysCreateCmd.Flags().String("project", "", "project name or ID the key is limited to")
	keysCreateCmd.Flags().String("level", "deploy", "what a limited key can do: deploy or read")
	keysCreateCmd.Flags().String("expires", "", "how long the key works, such as 12h or 30d")
	keysCreateCmd.Flags().Bool("full", false, "create a key that can do everything you can")
	keysCmd.AddCommand(keysCreateCmd, keysListCmd, keysRevokeCmd)
	rootCmd.AddCommand(keysCmd)
}
