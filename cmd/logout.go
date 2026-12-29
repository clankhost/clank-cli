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

An access key you saved yourself is only removed from this computer. It keeps
working elsewhere until you revoke it with 'clank keys revoke'.`,
	Args: cobra.NoArgs,
	RunE: runLogout,
}

func runLogout(cmd *cobra.Command, args []string) error {
	saved, err := config.ClearLogin()
	if err != nil {
		return err
	}

	// End it on the server too. The saved login is already gone, so a failure
	// here still leaves this computer logged out.
	ended := false
	if saved.Token != "" && saved.BaseURL != "" {
		client := api.New(saved.BaseURL, saved.Token)
		if api.IsAccessKey(saved.Token) {
			ended, err = api.RevokeLoginKey(client)
		} else {
			err = api.Logout(client)
			ended = err == nil
		}
		switch {
		case api.IsUnauthorized(err):
			ended = true // it had already stopped working
		case err != nil:
			ended = false
			fmt.Fprintf(os.Stderr, "Could not end the login on the server: %v\nIf it is listed as \"CLI login\" under Account Settings > Access keys, revoke it there.\n", err)
		case !ended:
			fmt.Fprintln(os.Stderr, "The access key you saved still works elsewhere. To stop it, use 'clank keys revoke' or the dashboard.")
		}
	}
	for _, name := range []string{"CLANK_TOKEN", "CLANK_API_KEY"} {
		if os.Getenv(name) != "" {
			fmt.Fprintf(os.Stderr, "%s is still set, so commands in this shell keep using it.\n", name)
		}
	}

	if output.IsJSON() {
		return output.JSON(map[string]any{"logged_out": true, "login_ended": ended})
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
