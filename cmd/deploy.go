package cmd

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/signal"
	"strings"
	"sync"
	"time"

	"github.com/clankhost/clank-cli/internal/api"
	"github.com/clankhost/clank-cli/internal/output"
	"github.com/clankhost/clank-cli/internal/sse"
	"github.com/spf13/cobra"
)

// exitFunc wraps os.Exit so tests can observe exit codes without terminating the test process.
var exitFunc = os.Exit

var deployCmd = &cobra.Command{
	Use:   "deploy <service-id>",
	Short: "Trigger a deployment for a service",
	Long: `Triggers a manual deploy and streams build logs + deployment events in real time.

Use --image to deploy a pre-built registry image instead of building from source.
This enables the "build once, deploy many" pattern for services that share code.

Use --no-follow to return immediately after triggering. Combine with --wait to
block until the deployment reaches a terminal status (active/failed) without
streaming logs — ideal for CI/CD scripts.`,
	Example: `  clank deploy <service-id>
  clank deploy <service-id> --image registry.clank.host/team/svc:abc123
  clank deploy <service-id> --no-follow --wait`,
	Args: cobra.ExactArgs(1),
	RunE: runDeploy,
}

func runDeploy(cmd *cobra.Command, args []string) error {
	noFollow, _ := cmd.Flags().GetBool("no-follow")
	wait, _ := cmd.Flags().GetBool("wait")
	timeout, _ := cmd.Flags().GetInt("timeout")
	imageTag, _ := cmd.Flags().GetString("image")
	force, _ := cmd.Flags().GetBool("force")

	client := newClient()
	serviceID, err := resolveServiceID(client, args[0])
	if err != nil {
		return err
	}

	deployment, err := api.TriggerDeployWithOptions(client, serviceID, api.DeployRequest{
		ImageTag: imageTag,
		Image:    imageTag,
		Force:    force,
	})
	if err != nil {
		if api.IsConflict(err) {
			return fmt.Errorf("a deployment is already in progress for this service")
		}
		return err
	}

	if output.IsJSON() {
		if wait {
			finalDep, code := waitForDeployment(client, deployment.ID, timeout, true)
			if finalDep != nil {
				_ = output.JSON(finalDep)
			} else {
				_ = output.JSON(deployment)
			}
			if finalDep == nil {
				finalDep = deployment
			}
			return waitError(finalDep, code, timeout)
		}
		return output.JSON(deployment)
	}

	fmt.Printf("Deployment %s triggered (%s)\n", output.ShortID(deployment.ID), deployment.Status)

	if noFollow || wait {
		fmt.Printf("Deployment ID: %s\n", deployment.ID)
		if wait {
			_, code := waitForDeployment(client, deployment.ID, timeout, false)
			if code != 0 {
				os.Exit(code)
			}
		}
		return nil
	}

	return followDeployment(client, deployment.ID)
}

// waitError turns a waitForDeployment exit code into an error that carries it.
func waitError(dep *api.Deployment, code, timeoutSec int) error {
	switch {
	case code == 0:
		return nil
	case code == 2 && dep.Status == "pending":
		return &exitError{code, fmt.Sprintf("timed out after %ds: deployment %s is still pending; %s", timeoutSec, dep.ID, pendingHint)}
	case code == 2:
		return &exitError{code, fmt.Sprintf("timed out after %ds waiting for deployment %s", timeoutSec, dep.ID)}
	case code == 130:
		return &exitError{code, fmt.Sprintf("interrupted; deployment %s continues in the background", dep.ID)}
	case !api.IsTerminalStatus(dep.Status):
		return &exitError{code, fmt.Sprintf("could not confirm the result of deployment %s (last status: %s)", dep.ID, dep.Status)}
	case dep.ErrorMessage != nil && *dep.ErrorMessage != "":
		return &exitError{code, fmt.Sprintf("deployment %s ended with status %s: %s", dep.ID, dep.Status, *dep.ErrorMessage)}
	default:
		return &exitError{code, fmt.Sprintf("deployment %s ended with status %s", dep.ID, dep.Status)}
	}
}

// followDeployment streams build logs and deployment events until a terminal state.
func followDeployment(client *api.Client, deploymentID string) error {
	// Set up signal handling for graceful shutdown.
	sigCh := make(chan os.Signal, 1)
	signal.Notify(sigCh, os.Interrupt)
	defer signal.Stop(sigCh)

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	var wg sync.WaitGroup
	done := make(chan struct{})
	exitCode := 0

	// Stream build logs (cancelled as soon as deployment events reach a terminal state).
	wg.Add(1)
	go func() {
		defer wg.Done()
		streamBuildLogs(ctx, client, deploymentID)
	}()

	// Stream deployment events.
	wg.Add(1)
	go func() {
		defer wg.Done()
		defer cancel()
		code := streamDeployEvents(ctx, client, deploymentID)
		exitCode = code
	}()

	// Wait for completion.
	go func() {
		wg.Wait()
		close(done)
	}()

	select {
	case <-sigCh:
		cancel()
		fmt.Fprintln(os.Stderr, "\nInterrupted. Deployment continues in background.")
		fmt.Fprintf(os.Stderr, "Check status: clank deployments info %s\n", deploymentID)
		exitFunc(130)
		return nil
	case <-done:
		if exitCode != 0 {
			exitFunc(exitCode)
		}
		return nil
	}
}

// buildLogData is the JSON payload for build_log SSE events.
type buildLogData struct {
	Line      string `json:"line"`
	Timestamp string `json:"timestamp"`
}

func streamBuildLogs(ctx context.Context, client *api.Client, deploymentID string) {
	body, err := client.SSEStreamContext(ctx, fmt.Sprintf("/api/deployments/%s/logs/stream", deploymentID))
	if err != nil {
		// Build logs may not be available (e.g., rollback). Not fatal.
		return
	}

	stopClose := context.AfterFunc(ctx, func() {
		_ = body.Close()
	})
	defer stopClose()

	reader := sse.NewReader(body)
	defer reader.Close()

	for {
		if ctx.Err() != nil {
			return
		}

		evt, err := reader.Next()
		if err == io.EOF {
			return
		}
		if err != nil {
			return
		}

		if evt.Type == "build_log" {
			var data buildLogData
			if json.Unmarshal([]byte(evt.Data), &data) == nil {
				fmt.Println(data.Line)
			}
		}
	}
}

// deployEventData is the JSON payload for deployment_event SSE events.
type deployEventData struct {
	ID        string `json:"id"`
	EventType string `json:"event_type"`
	Message   string `json:"message"`
	Timestamp string `json:"timestamp"`
}

func streamDeployEvents(ctx context.Context, client *api.Client, deploymentID string) int {
	body, err := client.SSEStreamContext(ctx, fmt.Sprintf("/api/deployments/%s/events/stream", deploymentID))
	if err != nil {
		if ctx.Err() != nil {
			return 0
		}
		fmt.Fprintf(os.Stderr, "Failed to stream events: %v\n", err)
		// Fall back to polling.
		return pollFinalStatus(ctx, client, deploymentID)
	}

	stopClose := context.AfterFunc(ctx, func() {
		_ = body.Close()
	})
	defer stopClose()

	reader := sse.NewReader(body)
	defer reader.Close()

	for {
		if ctx.Err() != nil {
			return 0
		}

		evt, err := reader.Next()
		if err == io.EOF {
			// Stream ended — check final status.
			return pollFinalStatus(ctx, client, deploymentID)
		}
		if err != nil {
			if ctx.Err() != nil {
				return 0
			}
			return pollFinalStatus(ctx, client, deploymentID)
		}

		if evt.Type == "deployment_event" {
			var data deployEventData
			if json.Unmarshal([]byte(evt.Data), &data) == nil {
				fmt.Printf("--> %s: %s\n", output.StatusColor(data.EventType), data.Message)

				// Check for terminal states.
				status := extractStatus(data.EventType)
				if api.IsTerminalStatus(status) {
					if status == "active" {
						fmt.Println("\nDeployment succeeded!")
						return 0
					}
					fmt.Fprintf(os.Stderr, "\nDeployment %s.\n", status)
					return 1
				}
			}
		}
	}
}

// extractStatus converts event types like "deployment.active" to status "active".
func extractStatus(eventType string) string {
	parts := splitLast(eventType, ".")
	if len(parts) == 2 {
		return parts[1]
	}
	return eventType
}

func splitLast(s, sep string) []string {
	idx := len(s) - 1
	for idx >= 0 {
		if string(s[idx]) == sep {
			return []string{s[:idx], s[idx+1:]}
		}
		idx--
	}
	return []string{s}
}

// Polling parameters for pollFinalStatus (overridable in tests).
var (
	pollFinalInitialInterval = 1 * time.Second
	pollFinalMaxInterval     = 5 * time.Second
	pollFinalTimeout         = 10 * time.Minute
	pollFinalMaxErrors       = 5
)

// pollFinalStatus polls deployment status until a terminal state is reached,
// the context is cancelled, or the timeout / error budget is exhausted.
func pollFinalStatus(ctx context.Context, client *api.Client, deploymentID string) int {
	deadline := time.NewTimer(pollFinalTimeout)
	defer deadline.Stop()

	interval := pollFinalInitialInterval
	lastStatus := ""
	consecutiveErrors := 0

	for {
		if ctx.Err() != nil {
			return 0
		}

		dep, err := api.GetDeploymentContext(ctx, client, deploymentID)
		if err != nil {
			if ctx.Err() != nil {
				return 0
			}
			consecutiveErrors++
			if consecutiveErrors >= pollFinalMaxErrors {
				fmt.Fprintf(os.Stderr, "Could not check deployment status: %v\n", err)
				return 1
			}
		} else {
			consecutiveErrors = 0
			if api.IsTerminalStatus(dep.Status) {
				fmt.Printf("Final status: %s\n", output.StatusColor(dep.Status))
				if dep.Status == "active" {
					return 0
				}
				if dep.ErrorMessage != nil {
					fmt.Fprintf(os.Stderr, "Error: %s\n", *dep.ErrorMessage)
				}
				return 1
			}
			if dep.Status != lastStatus {
				fmt.Printf("Waiting for deployment... (%s)\n", output.StatusColor(dep.Status))
				lastStatus = dep.Status
			}
		}

		timer := time.NewTimer(interval)
		select {
		case <-ctx.Done():
			timer.Stop()
			return 0
		case <-deadline.C:
			timer.Stop()
			fmt.Fprintf(os.Stderr, "Timed out waiting for deployment %s to finish.\n", deploymentID)
			return 1
		case <-timer.C:
			if interval < pollFinalMaxInterval {
				interval *= 2
				if interval > pollFinalMaxInterval {
					interval = pollFinalMaxInterval
				}
			}
		}
	}
}

// waitPollInterval is the polling cadence for --wait (overridable in tests).
var waitPollInterval = 3 * time.Second

// pendingHintAfter is how long a deployment may stay pending before --wait
// says why (overridable in tests).
var pendingHintAfter = 20 * time.Second

const pendingHint = "the server has not picked up this deployment; check that its agent is connected with 'clank servers list' (it starts by itself once the agent reconnects)"

// buildStarted reports whether the server has begun building a deployment. If
// that cannot be checked it says yes, so nobody is told to look at a healthy server.
func buildStarted(client *api.Client, deploymentID string) bool {
	events, err := api.GetDeploymentEvents(client, deploymentID)
	if err != nil {
		return true
	}
	for _, e := range events {
		if strings.HasPrefix(e.EventType, "build.") {
			return true
		}
	}
	return false
}

// waitForDeployment polls deployment status until it reaches a terminal state.
// When quiet is true, stdout is left clean (for -o json callers).
// Returns the latest observed Deployment and exit code (0 active, 1 failure, 2 timeout, 130 interrupted).
func waitForDeployment(client *api.Client, deploymentID string, timeoutSec int, quiet bool) (*api.Deployment, int) {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stop()
	return waitForDeploymentContext(ctx, client, deploymentID, timeoutSec, quiet)
}

func waitForDeploymentContext(ctx context.Context, client *api.Client, deploymentID string, timeoutSec int, quiet bool) (*api.Deployment, int) {
	ticker := time.NewTicker(waitPollInterval)
	defer ticker.Stop()

	deadline := time.NewTimer(time.Duration(timeoutSec) * time.Second)
	defer deadline.Stop()

	lastStatus := ""
	var latest *api.Deployment
	started, hinted, building := time.Now(), false, false

	check := func() (*api.Deployment, int, bool) {
		dep, err := api.GetDeploymentContext(ctx, client, deploymentID)
		if err != nil {
			if ctx.Err() != nil {
				if !quiet {
					fmt.Println("\nInterrupted. Deployment continues in background.")
				}
				return latest, 130, true
			}
			if !quiet {
				fmt.Fprintf(os.Stderr, "Error checking status: %v\n", err)
			}
			// Retrying cannot fix a revoked key or a deleted deployment.
			var apiErr *api.APIError
			if errors.As(err, &apiErr) && (apiErr.StatusCode == 401 || apiErr.StatusCode == 403 || apiErr.StatusCode == 404) {
				return latest, 1, true
			}
			return latest, 0, false
		}
		latest = dep

		// A deployment stays pending while it builds; only its events show that.
		if dep.Status == "pending" {
			building = building || buildStarted(client, deploymentID)
			if building {
				dep.Status = "building"
			}
		}

		// On stderr, so it is safe with -o json.
		if !hinted && dep.Status == "pending" && time.Since(started) >= pendingHintAfter {
			fmt.Fprintln(os.Stderr, "Still pending: "+pendingHint)
			hinted = true
		}

		if !quiet && dep.Status != lastStatus {
			fmt.Printf("Waiting... (%s)\n", output.StatusColor(dep.Status))
			lastStatus = dep.Status
		}

		if api.IsTerminalStatus(dep.Status) {
			if !quiet {
				fmt.Printf("Final status: %s\n", output.StatusColor(dep.Status))
			}
			if dep.Status == "active" {
				return dep, 0, true
			}
			if !quiet && dep.ErrorMessage != nil {
				fmt.Fprintf(os.Stderr, "Error: %s\n", *dep.ErrorMessage)
			}
			return dep, 1, true
		}
		return latest, 0, false
	}

	// Check immediately before waiting a full tick.
	if dep, code, done := check(); done {
		return dep, code
	}

	for {
		select {
		case <-ctx.Done():
			if !quiet {
				fmt.Println("\nInterrupted. Deployment continues in background.")
			}
			return latest, 130
		case <-deadline.C:
			if !quiet {
				fmt.Fprintf(os.Stderr, "Timed out after %ds waiting for deployment.\n", timeoutSec)
				fmt.Fprintf(os.Stderr, "Check status: clank deployments info %s\n", deploymentID)
			}
			return latest, 2
		case <-ticker.C:
			if dep, code, done := check(); done {
				return dep, code
			}
		}
	}
}

func init() {
	deployCmd.Flags().String("image", "", "deploy a pre-built image instead of building from source")
	deployCmd.Flags().Bool("force", false, "bypass the deploy disk guard if Clank predicts low Docker disk space")
	deployCmd.Flags().Bool("no-follow", false, "don't stream logs; just print deployment ID and exit")
	deployCmd.Flags().Bool("wait", false, "block until terminal status (use with --no-follow)")
	deployCmd.Flags().Int("timeout", 600, "max seconds to wait with --wait")
	rootCmd.AddCommand(deployCmd)
}
