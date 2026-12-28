package cmd

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/url"
	"os"
	"os/signal"
	"strings"
	"time"

	"github.com/clankhost/clank-cli/internal/api"
	"github.com/clankhost/clank-cli/internal/output"
	"github.com/clankhost/clank-cli/internal/sse"
	"github.com/spf13/cobra"
	"golang.org/x/term"
)

var logsCmd = &cobra.Command{
	Use:   "logs <service>",
	Short: "Show logs for a service",
	Long: `Show runtime logs from the active container. Use --build to show the logs of
a specific deployment instead.

In a terminal the command keeps streaming until you press Ctrl+C. When output is
piped, or with -o json, it prints the recent logs and exits. Use --follow or
--follow=false to choose explicitly.

Time-based filtering:
  --since 1h          logs from the last hour
  --since 30m         logs from the last 30 minutes
  --since 2d          logs from the last 2 days
  --since 2026-03-18T10:00:00Z   logs since a specific time
  --until 2026-03-18T11:00:00Z   logs until a specific time

When --until is specified, the stream ends after returning historical logs.`,
	Args: cobra.ExactArgs(1),
	RunE: runLogs,
}

// runtimeLogData is the JSON payload for runtime_log SSE events.
type runtimeLogData struct {
	Line string `json:"line"`
}

func runLogs(cmd *cobra.Command, args []string) error {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stop()
	return runLogsWithContext(ctx, cmd, args)
}

func runLogsWithContext(ctx context.Context, cmd *cobra.Command, args []string) error {
	buildDeploymentID, _ := cmd.Flags().GetString("build")
	tail, _ := cmd.Flags().GetInt("tail")
	since, _ := cmd.Flags().GetString("since")
	until, _ := cmd.Flags().GetString("until")

	client := newClient()

	follow := term.IsTerminal(int(os.Stdout.Fd())) && !output.IsJSON()
	if cmd.Flags().Changed("follow") {
		follow, _ = cmd.Flags().GetBool("follow")
	}
	if follow && output.IsJSON() {
		return fmt.Errorf("--follow cannot be combined with -o json")
	}
	if buildDeploymentID != "" && !follow {
		lines, err := api.DeploymentLogs(client, buildDeploymentID)
		if err != nil {
			return err
		}
		return printLogLines(lines)
	}
	if !follow && until == "" {
		until = time.Now().UTC().Format(time.RFC3339) // an end time makes the stream finite
	}

	var path string
	var eventType string

	if buildDeploymentID != "" {
		// Build logs for a specific deployment.
		path = fmt.Sprintf("/api/deployments/%s/logs/stream", buildDeploymentID)
		eventType = "build_log"
	} else {
		// Runtime logs for the active container.
		serviceID, err := resolveServiceID(client, args[0])
		if err != nil {
			return err
		}
		params := url.Values{}
		params.Set("tail", fmt.Sprintf("%d", tail))
		if since != "" {
			params.Set("since", since)
		}
		if until != "" {
			params.Set("until", until)
		}
		path = fmt.Sprintf("/api/services/%s/logs/stream?%s", serviceID, params.Encode())
		eventType = "runtime_log"
	}

	body, err := client.SSEStreamContext(ctx, path)
	if err != nil {
		if ctx.Err() != nil {
			fmt.Fprintln(os.Stderr, "\nDisconnected.")
			return nil
		}
		if api.IsNotFound(err) {
			var apiErr *api.APIError
			if errors.As(err, &apiErr) && strings.TrimSpace(apiErr.Detail) != "" {
				return err
			}
			return fmt.Errorf("no active deployment found for this service")
		}
		return err
	}

	stopClose := context.AfterFunc(ctx, func() {
		_ = body.Close()
	})
	defer stopClose()

	reader := sse.NewReader(body)
	defer reader.Close()

	var collected []string // -o json only
	emit := func(line string) {
		if output.IsJSON() {
			collected = append(collected, line)
			return
		}
		fmt.Println(line)
	}

	// Stream in a goroutine so we can listen for cancellation.
	errCh := make(chan error, 1)
	go func() {
		for {
			evt, err := reader.Next()
			if err == io.EOF {
				errCh <- nil
				return
			}
			if err != nil {
				errCh <- err
				return
			}

			if evt.Type == eventType {
				switch eventType {
				case "runtime_log":
					var data runtimeLogData
					if json.Unmarshal([]byte(evt.Data), &data) == nil {
						emit(data.Line)
					}
				case "build_log":
					var data buildLogData
					if json.Unmarshal([]byte(evt.Data), &data) == nil {
						emit(data.Line)
					}
				}
			}
		}
	}()

	select {
	case <-ctx.Done():
		fmt.Fprintln(os.Stderr, "\nDisconnected.")
		return nil
	case err := <-errCh:
		if ctx.Err() != nil {
			fmt.Fprintln(os.Stderr, "\nDisconnected.")
			return nil
		}
		if err == nil && output.IsJSON() {
			return printLogLines(collected)
		}
		return err
	}
}

func printLogLines(lines []string) error {
	if output.IsJSON() {
		if lines == nil {
			lines = []string{}
		}
		return output.JSON(map[string]any{"lines": lines, "count": len(lines)})
	}
	for _, line := range lines {
		fmt.Println(line)
	}
	return nil
}

func init() {
	logsCmd.Flags().Int("tail", 200, "number of lines to tail (runtime logs only)")
	logsCmd.Flags().String("build", "", "show the logs of a specific deployment ID")
	logsCmd.Flags().BoolP("follow", "f", false, "keep streaming new logs (default: only in a terminal)")
	logsCmd.Flags().String("since", "", "show logs since time (e.g. 1h, 30m, 2d, or RFC3339 timestamp)")
	logsCmd.Flags().String("until", "", "show logs until time (e.g. 1h, 30m, or RFC3339 timestamp)")
	rootCmd.AddCommand(logsCmd)
}
