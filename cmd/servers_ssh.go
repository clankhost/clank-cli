package cmd

import (
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"strings"
	"time"

	"github.com/clankhost/clank-cli/internal/api"
	"github.com/clankhost/clank-cli/internal/output"
)

// Exit codes of sshCheck.
const (
	sshNoRoot    = 41
	sshConnected = 42
)

// sshCheck runs on the server before anything is created or installed.
var sshCheck = fmt.Sprintf(`if [ "$(id -u)" = 0 ]; then s=; elif sudo -n true 2>/dev/null; then s="sudo -n"; else exit %d; fi
if $s test -e /etc/clank-agent/config.yaml; then exit %d; fi`, sshNoRoot, sshConnected)

// serverOnlineTimeout is how long to wait for the agent once it is installed.
var serverOnlineTimeout = time.Minute

// runSSH feeds a script to sh on the target. The script goes through stdin, so
// the enrollment token never shows up in a process list on this computer.
var runSSH = func(target, script string, out io.Writer) error {
	c := exec.Command("ssh", "-o", "ConnectTimeout=15", "--", target, "sh")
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

	fmt.Fprintf(os.Stderr, "Connecting to %s...\n", target)
	if err := runSSH(target, sshCheck, io.Discard); err != nil {
		var exit *exec.ExitError
		if errors.As(err, &exit) {
			switch exit.ExitCode() {
			case sshNoRoot:
				return fmt.Errorf("%s cannot use sudo without a password. Connect as root, or run 'clank servers add %s' and paste the command it prints on the server", target, name)
			case sshConnected:
				return fmt.Errorf("%s is already connected to Clank. See 'clank servers list'", target)
			}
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
	installErr := runSSH(target, token.InstallCommand, os.Stderr)
	server, err := waitForServerOnline(client, token.ServerID, installErr == nil)
	if err != nil {
		return fmt.Errorf("the agent may be installed, but Clank could not be reached to check: %w", err)
	}
	if server.Status != "online" {
		if installErr != nil && server.LastHeartbeatAt == nil {
			// Nothing connected, so do not leave an empty server behind.
			if api.DeleteServer(client, token.ServerID) == nil {
				return fmt.Errorf("the install did not finish. Fix the problem above and run the same command again")
			}
		}
		return fmt.Errorf("the server has not come online yet. Run 'journalctl -u clank-agent -n 50' on it to see why")
	}

	if output.IsJSON() {
		return output.JSON(map[string]any{
			"id": server.ID, "server_id": server.ID, "name": server.Name, "status": server.Status,
		})
	}
	fmt.Printf("%s is online. Run 'clank ship' in an app's folder to deploy it.\n", server.Name)
	return nil
}

// waitForServerOnline returns the server once it is online, or as it is when
// the time runs out. Without wait it looks once.
func waitForServerOnline(client *api.Client, id string, wait bool) (*api.Server, error) {
	deadline := time.Now().Add(serverOnlineTimeout)
	for {
		server, err := api.GetServer(client, id)
		done := !wait || time.Now().After(deadline)
		if done || (err == nil && server.Status == "online") {
			return server, err
		}
		time.Sleep(waitPollInterval)
	}
}
