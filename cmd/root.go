package cmd

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"strings"

	"github.com/clankhost/clank-cli/internal/api"
	"github.com/clankhost/clank-cli/internal/config"
	"github.com/clankhost/clank-cli/internal/output"
	"github.com/spf13/cobra"
)

var (
	cfgFile string
	cfg     *config.Config
)

var rootCmd = &cobra.Command{
	Use:   "clank",
	Short: "CLI for the Clank PaaS platform",
	Long:  "Deploy and manage containerized apps on Clank from your terminal.",
	PersistentPreRunE: func(cmd *cobra.Command, args []string) error {
		// Skip config loading for commands that don't need it.
		if skipConfigLoad(cmd) {
			return nil
		}

		config.SetConfigPath(cfgFile)
		var err error
		cfg, err = config.Load(cfgFile)
		if err != nil {
			return fmt.Errorf("loading config: %w", err)
		}

		// Guard: commands that need API access require a configured base URL.
		if cfg.BaseURL == "" && needsBaseURL(cmd) {
			return fmt.Errorf(
				"no platform URL configured\n\n" +
					"Set it with:  clank config set base_url https://your-clank-instance.com\n" +
					"Or export:    CLANK_URL=https://your-clank-instance.com")
		}

		return nil
	},
	SilenceUsage:  true,
	SilenceErrors: true,
}

// Execute runs the root command.
func Execute() error {
	if err := rootCmd.Execute(); err != nil {
		printError(err)
		return err
	}
	return nil
}

// exitError is an error that asks for a specific process exit code.
type exitError struct {
	code int
	msg  string
}

func (e *exitError) Error() string { return e.msg }

// codedError is an error with a stable type that scripts and agents can branch
// on, and optionally the next step to take.
type codedError struct {
	exitError
	errType string
	hint    string
}

func (e *codedError) Error() string {
	if e.hint == "" {
		return e.msg
	}
	return e.msg + "\nHint: " + e.hint
}

func (e *codedError) Unwrap() error { return &e.exitError }

// ExitCode returns the process exit code for an error returned by Execute.
func ExitCode(err error) int {
	var e *exitError
	if errors.As(err, &e) {
		return e.code
	}
	if err != nil {
		return 1
	}
	return 0
}

// printError writes err to stderr, as one JSON object with -o json so that
// scripts and coding agents can branch on status_code and type. Stdout is
// reserved for command results.
func printError(err error) {
	if !output.IsJSON() {
		fmt.Fprintln(os.Stderr, err)
		return
	}
	body := struct {
		Message    string `json:"message"`
		StatusCode int    `json:"status_code,omitempty"`
		Type       string `json:"type,omitempty"`
		Hint       string `json:"hint,omitempty"`
	}{Message: err.Error()}
	var apiErr *api.APIError
	if errors.As(err, &apiErr) {
		body.StatusCode, body.Type, body.Hint = apiErr.StatusCode, apiErr.ErrorType, apiErr.Hint
		body.Message = strings.TrimSuffix(body.Message, "\nHint: "+apiErr.Hint)
	}
	var coded *codedError
	if errors.As(err, &coded) {
		body.Message, body.Type, body.Hint = coded.msg, coded.errType, coded.hint
	}
	data, _ := json.Marshal(map[string]any{"error": body})
	fmt.Fprintln(os.Stderr, string(data))
}

// skipConfigLoad returns true if the command doesn't need any config.
func skipConfigLoad(cmd *cobra.Command) bool {
	switch cmd.Name() {
	case "version", "completion", "__complete", "__completeNoDesc":
		return true
	}
	for p := cmd; p != nil; p = p.Parent() {
		if p.Name() == "skill" {
			return true
		}
	}
	return false
}

// needsBaseURL returns true if the command requires a configured platform URL.
func needsBaseURL(cmd *cobra.Command) bool {
	// Commands that work without a base URL.
	switch cmd.Name() {
	case "init", "logout":
		return false
	}
	// All config and skill subcommands work without a base URL.
	for p := cmd; p != nil; p = p.Parent() {
		if p.Name() == "config" || p.Name() == "skill" {
			return false
		}
	}
	return true
}

// newClient returns an API client configured with team context.
func newClient() *api.Client {
	client := api.New(cfg.BaseURL, cfg.Token)
	client.TeamID = cfg.TeamID
	return client
}

func init() {
	rootCmd.PersistentFlags().StringVar(&cfgFile, "config", "", "config file (default ~/.config/clank/config.yaml)")
	rootCmd.PersistentFlags().StringVarP(&output.Format, "output", "o", "", "output format: json or table (default table)")
	rootCmd.AddCommand(execCmd)
}
