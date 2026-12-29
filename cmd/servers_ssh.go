package cmd

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"os/signal"
	"strings"
	"time"

	"github.com/clankhost/clank-cli/internal/api"
	"github.com/clankhost/clank-cli/internal/output"
	"golang.org/x/term"
)

// Exit codes of the scripts below.
const (
	sshNoRoot      = 41
	sshConnected   = 42
	sshNotEnrolled = 43
)

// sshCheck runs on the server before anything is created or installed.
var sshCheck = fmt.Sprintf(`if [ "$(id -u)" = 0 ]; then s=; elif sudo -n true 2>/dev/null; then s="sudo -n"; else exit %d; fi
if $s test -e /etc/clank-agent/config.yaml; then exit %d; fi`, sshNoRoot, sshConnected)

// installScript runs the install command, then checks whether the server got its
// Clank identity. The command's own exit code cannot tell: it is 0 when the
// installer could not be downloaded.
func installScript(command string) string {
	return fmt.Sprintf(`%s
r=$?
if [ "$(id -u)" = 0 ]; then s=; else s="sudo -n"; fi
$s test -e /etc/clank-agent/config.yaml || exit %d
exit $r`, command, sshNotEnrolled)
}

// serverOnlineTimeout is how long to wait for the agent once it is installed.
var serverOnlineTimeout = time.Minute

// runSSH feeds a script to sh on the target. The script goes through stdin, so
// the enrollment token never shows up in a process list on this computer.
var runSSH = func(ctx context.Context, target, script string, out io.Writer) error {
	args := []string{"-o", "ConnectTimeout=15"}
	if !term.IsTerminal(int(os.Stdin.Fd())) {
		// Nobody can answer a prompt, so fail instead of waiting for one.
		args = append(args, "-o", "BatchMode=yes")
	}
	c := exec.CommandContext(ctx, "ssh", append(args, "--", target, "sh")...)
	c.Stdin = strings.NewReader(script + "\n")
	c.Stdout, c.Stderr = out, os.Stderr
	return c.Run()
}

// addServerOverSSH creates a server in Clank, installs its agent over SSH and
// waits until it is online.
func addServerOverSSH(client *api.Client, name, target string) error {
	if target == "" || strings.HasPrefix(target, "-") {
		return fmt.Errorf("--ssh needs a server to connect to, such as root@203.0.113.10")
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stop()

	fmt.Fprintf(os.Stderr, "Connecting to %s...\n", target)
	if err := runSSH(ctx, target, sshCheck, io.Discard); err != nil {
		if ctx.Err() != nil {
			return errors.New("stopped. Nothing was changed")
		}
		switch exitCode(err) {
		case sshNoRoot:
			return fmt.Errorf("%s cannot use sudo without a password. Connect as root, or run 'clank servers add %s' and paste the command it prints on the server", target, name)
		case sshConnected:
			return fmt.Errorf("%s is already connected to Clank. If it is not in 'clank servers list', uninstall the agent there first: https://docs.clank.host/how-to/servers/install-agent-linux/#uninstalling", target)
		}
		if errors.Is(err, exec.ErrNotFound) {
			return fmt.Errorf("ssh is not installed on this computer. Run 'clank servers add %s' and paste the command it prints on the server", name)
		}
		return fmt.Errorf("could not connect. Check that 'ssh %s' works, then try again", target)
	}

	token, err := api.CreateServer(client, name)
	if err != nil {
		return err
	}
	err = runSSH(ctx, target, installScript(token.InstallCommand), os.Stderr)
	if exitCode(err) == sshNotEnrolled {
		// The agent never connected, so do not leave an empty server behind.
		if err := api.DeleteServer(client, token.ServerID); err != nil {
			return fmt.Errorf("the install did not finish. Fix the problem above, run 'clank servers remove %s', then try again", token.ServerID)
		}
		return errors.New("the install did not finish. Fix the problem above and run the same command again")
	}
	// After any other error, such as a dropped connection, the agent may still come online.
	server, err := waitForServerOnline(ctx, client, token.ServerID)
	if ctx.Err() != nil {
		return fmt.Errorf("stopped waiting. The install may still be running on the server. 'clank servers list' shows when it is online, and 'clank servers remove %s' removes it", token.ServerID)
	}
	if err != nil {
		return fmt.Errorf("the agent may be installed, but Clank could not be reached to check: %w", err)
	}
	if server.Status != "online" {
		return errors.New("the server has not come online yet. Run 'journalctl -u clank-agent -n 50' on it to see why")
	}

	if output.IsJSON() {
		return output.JSON(map[string]any{
			"id": server.ID, "server_id": server.ID, "name": server.Name, "status": server.Status,
		})
	}
	fmt.Printf("%s is online. Run 'clank ship' in an app's folder to deploy it.\n", server.Name)
	return nil
}

// exitCode returns the exit code in err, or 0 if there is none.
func exitCode(err error) int {
	var exit *exec.ExitError
	if errors.As(err, &exit) {
		return exit.ExitCode()
	}
	return 0
}

// waitForServerOnline returns the server once it is online, or as it is when
// the time runs out or ctx ends.
func waitForServerOnline(ctx context.Context, client *api.Client, id string) (*api.Server, error) {
	deadline := time.Now().Add(serverOnlineTimeout)
	for {
		server, err := api.GetServer(client, id)
		if time.Now().After(deadline) || (err == nil && server.Status == "online") {
			return server, err
		}
		select {
		case <-ctx.Done():
			return server, err
		case <-time.After(waitPollInterval):
		}
	}
}
