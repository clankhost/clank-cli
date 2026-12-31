package cmd

import (
	"fmt"
	"os"
	"sort"
	"strings"

	"github.com/clankhost/clank-cli/internal/api"
	"github.com/clankhost/clank-cli/internal/output"
	"github.com/spf13/cobra"
)

var endpointsCmd = &cobra.Command{
	Use:     "endpoints",
	Aliases: []string{"ep"},
	Short:   "Manage a service's URLs, including your own domain",
}

var endpointsListCmd = &cobra.Command{
	Use:   "list <service-id>",
	Short: "List endpoints for a service",
	Args:  cobra.ExactArgs(1),
	RunE: func(cmd *cobra.Command, args []string) error {
		client := newClient()
		serviceID, err := resolveServiceID(client, args[0])
		if err != nil {
			return err
		}
		endpoints, err := api.ListEndpoints(client, serviceID)
		if err != nil {
			return err
		}

		if output.IsJSON() {
			return output.JSON(endpoints)
		}

		if len(endpoints) == 0 {
			if domains, domErr := api.ListDomains(client, serviceID); domErr == nil && len(domains) > 0 {
				fmt.Printf("No endpoints configured (found %d legacy domain(s) — run 'clank domains list %s' to view/manage them)\n", len(domains), serviceID)
				return nil
			}
			fmt.Println("No endpoints configured.")
			return nil
		}

		headers := []string{"ID", "PROVIDER", "STATUS", "URL", "PRIMARY"}
		rows := make([][]string, len(endpoints))
		for i, ep := range endpoints {
			url := "-"
			if ep.URL != nil {
				url = *ep.URL
			}
			provider := ep.Provider
			if ep.ProviderDisplay != nil {
				provider = *ep.ProviderDisplay
			}
			primary := ""
			if ep.IsPrimary {
				primary = "*"
			}
			rows[i] = []string{
				output.ShortID(ep.ID),
				provider,
				output.StatusColor(ep.Status),
				url,
				primary,
			}
		}
		output.Table(headers, rows)
		return nil
	},
}

// endpointProviders maps --type values to API provider names.
var endpointProviders = map[string]string{
	"public":            "public_direct",
	"cloudflare-tunnel": "public_tunnel_cloudflare",
	"tailscale":         "private_tailscale_https",
	"lan":               "lan_only",
	"byo-proxy":         "byo_proxy",
}

func endpointTypeNames() string {
	names := make([]string, 0, len(endpointProviders))
	for name := range endpointProviders {
		names = append(names, name)
	}
	sort.Strings(names)
	return strings.Join(names, ", ")
}

var endpointsCreateCmd = &cobra.Command{
	Use:   "create <service>",
	Short: "Give a service a URL",
	Long: `Give a service a URL.

With the default type (public) and no --hostname, Clank picks a free
<service>.<server-ip>.sslip.io address. For your own domain, point its DNS at
the server first.

For cloudflare-tunnel, put the tunnel token in CLANK_CF_TUNNEL_TOKEN so it stays
out of your shell history.`,
	Example: `  clank endpoints create web
  clank endpoints create web --hostname app.example.com --primary
  clank endpoints create web --type tailscale`,
	Args: cobra.ExactArgs(1),
	RunE: func(cmd *cobra.Command, args []string) error {
		typeName, _ := cmd.Flags().GetString("type")
		hostname, _ := cmd.Flags().GetString("hostname")
		primary, _ := cmd.Flags().GetBool("primary")
		pathPrefix, _ := cmd.Flags().GetString("path-prefix")

		provider, ok := endpointProviders[typeName]
		if !ok {
			return fmt.Errorf("unknown endpoint type %q (valid: %s)", typeName, endpointTypeNames())
		}
		req := api.CreateEndpointRequest{
			Provider:            provider,
			Hostname:            hostname,
			IsPrimary:           primary,
			TailscalePathPrefix: pathPrefix,
		}
		if typeName == "cloudflare-tunnel" {
			req.CFTunnelToken = os.Getenv("CLANK_CF_TUNNEL_TOKEN")
			if req.CFTunnelToken == "" {
				return fmt.Errorf("set CLANK_CF_TUNNEL_TOKEN to your Cloudflare tunnel token")
			}
		}

		client := newClient()
		serviceID, err := resolveServiceID(client, args[0])
		if err != nil {
			return err
		}
		ep, err := api.CreateEndpoint(client, serviceID, req)
		if err != nil {
			return err
		}

		if output.IsJSON() {
			return output.JSON(ep)
		}
		url := "-"
		if ep.URL != nil {
			url = *ep.URL
		}
		fmt.Printf("Created endpoint %s\n", ep.ID)
		fmt.Printf("  URL:    %s\n", url)
		fmt.Printf("  Status: %s\n", output.StatusColor(ep.Status))
		return nil
	},
}

var endpointsUpdateCmd = &cobra.Command{
	Use:   "update <endpoint-id>",
	Short: "Update endpoint hostname or primary status",
	Args:  cobra.ExactArgs(1),
	Example: `  clank endpoints update <endpoint-id> --hostname app.example.com
  clank endpoints update <endpoint-id> --primary`,
	RunE: func(cmd *cobra.Command, args []string) error {
		hostnameFlag := cmd.Flags().Lookup("hostname")
		primaryFlag := cmd.Flags().Lookup("primary")

		if !hostnameFlag.Changed && !primaryFlag.Changed {
			return fmt.Errorf("at least one of --hostname or --primary is required")
		}

		var req api.UpdateEndpointRequest

		if hostnameFlag.Changed {
			h, _ := cmd.Flags().GetString("hostname")
			req.Hostname = &h
		}

		if primaryFlag.Changed {
			p, _ := cmd.Flags().GetBool("primary")
			req.IsPrimary = &p
		}

		client := newClient()
		ep, err := api.UpdateEndpoint(client, args[0], req)
		if err != nil {
			return err
		}

		if output.IsJSON() {
			return output.JSON(ep)
		}

		url := "-"
		if ep.URL != nil {
			url = *ep.URL
		}
		fmt.Printf("Updated endpoint %s\n", output.ShortID(ep.ID))
		fmt.Printf("  URL:    %s\n", url)
		fmt.Printf("  Status: %s\n", output.StatusColor(ep.Status))
		return nil
	},
}

var endpointsRemoveCmd = &cobra.Command{
	Use:   "remove <endpoint-id>",
	Short: "Remove an endpoint",
	Args:  cobra.ExactArgs(1),
	RunE: func(cmd *cobra.Command, args []string) error {
		client := newClient()
		if err := api.DeleteEndpoint(client, args[0]); err != nil {
			return err
		}
		if output.IsJSON() {
			return output.JSON(map[string]any{"deleted": true, "id": args[0]})
		}
		fmt.Println("Endpoint removed.")
		return nil
	},
}

var endpointsCheckCmd = &cobra.Command{
	Use:   "check <endpoint-id>",
	Short: "Verify endpoint health and status",
	Args:  cobra.ExactArgs(1),
	RunE: func(cmd *cobra.Command, args []string) error {
		client := newClient()
		ep, err := api.CheckEndpoint(client, args[0])
		if err != nil {
			return err
		}

		if output.IsJSON() {
			return output.JSON(ep)
		}

		url := "-"
		if ep.URL != nil {
			url = *ep.URL
		}
		fmt.Printf("Endpoint %s — %s\n", output.ShortID(ep.ID), output.StatusColor(ep.Status))
		fmt.Printf("  URL: %s\n", url)
		if ep.LastError != nil {
			fmt.Printf("  Error: %s\n", *ep.LastError)
		}
		return nil
	},
}

func init() {
	endpointsUpdateCmd.Flags().String("hostname", "", "endpoint hostname/domain")
	endpointsUpdateCmd.Flags().Bool("primary", false, "set as primary endpoint")

	endpointsCreateCmd.Flags().String("type", "public", "how the service is reached: "+endpointTypeNames())
	endpointsCreateCmd.Flags().String("hostname", "", "your own hostname (default: generated)")
	endpointsCreateCmd.Flags().Bool("primary", false, "set as primary endpoint")
	endpointsCreateCmd.Flags().String("path-prefix", "", "path prefix (tailscale only)")

	endpointsCmd.AddCommand(endpointsListCmd)
	endpointsCmd.AddCommand(endpointsCreateCmd)
	endpointsCmd.AddCommand(endpointsUpdateCmd)
	endpointsCmd.AddCommand(endpointsRemoveCmd)
	endpointsCmd.AddCommand(endpointsCheckCmd)
	rootCmd.AddCommand(endpointsCmd)
}
