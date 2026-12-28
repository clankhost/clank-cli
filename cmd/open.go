package cmd

import (
	"fmt"

	"github.com/clankhost/clank-cli/internal/api"
	"github.com/clankhost/clank-cli/internal/output"
	"github.com/pkg/browser"
	"github.com/spf13/cobra"
)

var openCmd = &cobra.Command{
	Use:   "open <service>",
	Short: "Open a service URL in the default browser",
	Args:  cobra.ExactArgs(1),
	RunE:  runOpen,
}

// serviceURL returns the best URL for a service: its primary endpoint, else any
// endpoint, else a legacy domain. It returns "" when the service has none.
func serviceURL(client *api.Client, serviceID string) (string, error) {
	endpoints, err := api.ListEndpoints(client, serviceID)
	if err != nil {
		return "", fmt.Errorf("listing endpoints: %w", err)
	}
	if url := pickEndpointURL(endpoints); url != "" {
		return url, nil
	}

	domains, err := api.ListDomains(client, serviceID)
	if err != nil {
		return "", fmt.Errorf("listing domains: %w", err)
	}
	if len(domains) == 0 {
		return "", nil
	}
	domain := domains[0].Domain
	for _, d := range domains {
		if d.IsPrimary {
			domain = d.Domain
			break
		}
	}
	return "https://" + domain, nil
}

func pickEndpointURL(endpoints []api.Endpoint) string {
	url := ""
	for _, ep := range endpoints {
		if ep.URL == nil || *ep.URL == "" || ep.Status == "disabled" {
			continue
		}
		if ep.IsPrimary {
			return *ep.URL
		}
		if url == "" {
			url = *ep.URL
		}
	}
	return url
}

func runOpen(cmd *cobra.Command, args []string) error {
	client := newClient()
	serviceID, err := resolveServiceID(client, args[0])
	if err != nil {
		return err
	}
	url, err := serviceURL(client, serviceID)
	if err != nil {
		return err
	}
	if url == "" {
		return fmt.Errorf("this service has no URL — add one with 'clank endpoints create %s'", args[0])
	}

	if output.IsJSON() {
		return output.JSON(map[string]string{"url": url})
	}
	if printOnly, _ := cmd.Flags().GetBool("print"); printOnly {
		fmt.Println(url)
		return nil
	}

	fmt.Printf("Opening %s\n", url)
	if err := browser.OpenURL(url); err != nil {
		// If browser open fails, just print the URL.
		fmt.Printf("Could not open browser. Visit: %s\n", url)
	}
	return nil
}

func init() {
	openCmd.Flags().Bool("print", false, "print the URL instead of opening it")
	rootCmd.AddCommand(openCmd)
}
