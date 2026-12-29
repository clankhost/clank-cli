package cmd

import (
	"fmt"
	"io"
	"os"
	"strings"

	"github.com/clankhost/clank-cli/internal/api"
	"github.com/clankhost/clank-cli/internal/output"
	"github.com/spf13/cobra"
	"golang.org/x/term"
)

var registriesCmd = &cobra.Command{
	Use:   "registries",
	Short: "Manage sign-ins for private Docker images",
}

var registriesListCmd = &cobra.Command{
	Use:   "list",
	Short: "List the registries your team is signed in to",
	Args:  cobra.NoArgs,
	RunE: func(cmd *cobra.Command, args []string) error {
		teamID, err := requireTeamID()
		if err != nil {
			return err
		}
		registries, err := api.ListRegistries(newClient(), teamID)
		if err != nil {
			return err
		}
		if output.IsJSON() {
			return output.JSON(registries)
		}
		if len(registries) == 0 {
			fmt.Println("No registries.")
			return nil
		}
		rows := make([][]string, len(registries))
		for i, r := range registries {
			rows[i] = []string{r.Registry, r.Username, output.TimeSince(r.UpdatedAt)}
		}
		output.Table([]string{"REGISTRY", "USERNAME", "UPDATED"}, rows)
		return nil
	},
}

var registriesAddCmd = &cobra.Command{
	Use:   "add <registry>",
	Short: "Sign your team in to a registry",
	Long: `Sign your team in to a registry, so its services can use private images.

The command asks for the access token or password. To use it in a script, send
the token on standard input. Adding a registry again replaces its sign-in.`,
	Example: `  clank registries add ghcr.io --username octocat
  clank registries add docker.io --username acme < token.txt`,
	Args: cobra.ExactArgs(1),
	RunE: func(cmd *cobra.Command, args []string) error {
		teamID, err := requireTeamID()
		if err != nil {
			return err
		}
		username, _ := cmd.Flags().GetString("username")
		if strings.TrimSpace(username) == "" {
			return fmt.Errorf("--username is required")
		}
		password, err := readRegistryPassword(cmd.InOrStdin())
		if err != nil {
			return err
		}
		saved, err := api.SaveRegistry(newClient(), teamID, args[0], username, password)
		if err != nil {
			return err
		}
		if output.IsJSON() {
			return output.JSON(saved)
		}
		fmt.Printf("Saved %s. Your next deploy uses it.\n", saved.Registry)
		return nil
	},
}

var registriesRemoveCmd = &cobra.Command{
	Use:   "remove <registry>",
	Short: "Remove a registry sign-in",
	Args:  cobra.ExactArgs(1),
	RunE: func(cmd *cobra.Command, args []string) error {
		teamID, err := requireTeamID()
		if err != nil {
			return err
		}
		client := newClient()
		registries, err := api.ListRegistries(client, teamID)
		if err != nil {
			return err
		}
		for _, r := range registries {
			if !strings.EqualFold(r.Registry, args[0]) && r.ID != args[0] {
				continue
			}
			if err := api.DeleteRegistry(client, teamID, r.ID); err != nil {
				return err
			}
			if output.IsJSON() {
				return output.JSON(map[string]string{"registry": r.Registry, "status": "removed"})
			}
			fmt.Printf("Removed %s\n", r.Registry)
			return nil
		}
		return fmt.Errorf("your team has no sign-in for %q; see 'clank registries list'", args[0])
	},
}

// readRegistryPassword asks for the password without showing it, or reads all
// of a pipe or file: some registries use a key file of several lines.
func readRegistryPassword(in io.Reader) (string, error) {
	var raw []byte
	var err error
	if f, ok := in.(*os.File); ok && term.IsTerminal(int(f.Fd())) {
		fmt.Fprint(os.Stderr, "Access token or password: ")
		raw, err = term.ReadPassword(int(f.Fd()))
		fmt.Fprintln(os.Stderr)
	} else {
		raw, err = io.ReadAll(io.LimitReader(in, 64*1024))
	}
	if err != nil {
		return "", fmt.Errorf("reading the password: %w", err)
	}
	password := strings.TrimSpace(string(raw))
	if password == "" {
		return "", fmt.Errorf("no access token or password given")
	}
	return password, nil
}

func init() {
	registriesAddCmd.Flags().StringP("username", "u", "", "username for the registry")
	registriesCmd.AddCommand(registriesListCmd, registriesAddCmd, registriesRemoveCmd)
	rootCmd.AddCommand(registriesCmd)
}
