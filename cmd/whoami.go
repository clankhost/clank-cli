package cmd

import (
	"fmt"

	"github.com/clankhost/clank-cli/internal/api"
	"github.com/clankhost/clank-cli/internal/output"
	"github.com/spf13/cobra"
)

var whoamiCmd = &cobra.Command{
	Use:   "whoami",
	Short: "Show the currently authenticated user",
	RunE: func(cmd *cobra.Command, args []string) error {
		client := newClient()
		user, err := api.Me(client)
		if err != nil {
			if api.IsUnauthorized(err) {
				return fmt.Errorf("not logged in — run: clank login")
			}
			return fmt.Errorf("checking auth: %w", err)
		}

		if output.IsJSON() {
			return output.JSON(user)
		}

		fmt.Printf("%s\n", user.Email)
		if k := user.AccessKey; k != nil {
			fmt.Printf("Access key %q: %s access to project %s, expires %s\n",
				k.Name, k.AccessLevel, k.ProjectID, output.TimeUntil(k.ExpiresAt))
		}
		return nil
	},
}

func init() {
	rootCmd.AddCommand(whoamiCmd)
}
