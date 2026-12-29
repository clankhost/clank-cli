package cmd

import (
	"fmt"
	"os"

	"github.com/clankhost/clank-cli/internal/api"
	"github.com/clankhost/clank-cli/internal/config"
	"github.com/clankhost/clank-cli/internal/output"
	"github.com/spf13/cobra"
)

var logoutCmd = &cobra.Command{
	Use:   "logout",
	Short: "Log out and remove the saved login from this computer",
	Long: `End the login saved on this computer and forget the active team.

A saved access key is removed from this computer but keeps working elsewhere.
Revoke it with 'clank keys revoke'.`,
	Args: cobra.NoArgs,
	RunE: runLogout,
}

func runLogout(cmd *cobra.Command, args []string) error {
	saved, err := config.ClearLogin()
	if err != nil {
		return err
	}

	// End the session on the server too. The saved login is already gone, so a
	// failure here only means the session lasts until it expires by itself.
	ended := true
	if saved.Token != "" && !api.IsAccessKey(saved.Token) {
		if err := api.Logout(api.New(saved.BaseURL, saved.Token)); err != nil {
			ended = false
			fmt.Fprintf(os.Stderr, "Could not end the session on the server: %v\nIt expires by itself within 2 days.\n", err)
		}
	}
	for _, name := range []string{"CLANK_TOKEN", "CLANK_API_KEY"} {
		if os.Getenv(name) != "" {
			fmt.Fprintf(os.Stderr, "%s is still set, so commands in this shell keep using it.\n", name)
		}
	}

	if output.IsJSON() {
		return output.JSON(map[string]any{"logged_out": true, "session_ended": ended})
	}
	if saved.Token == "" {
		fmt.Println("You were not logged in.")
		return nil
	}
	fmt.Println("Logged out.")
	return nil
}

func init() {
	rootCmd.AddCommand(logoutCmd)
}
