package cmd

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/clankhost/clank-cli/internal/initdetect"
	"github.com/clankhost/clank-cli/internal/output"
	"github.com/spf13/cobra"
)

var initCmd = &cobra.Command{
	Use:   "init",
	Short: "Check that a project can be deployed and write clank.toml",
	Long: `Detect the project type and create a clank.toml with its port. Does NOT deploy.

No Dockerfile is written: Clank generates one when it builds. Add your own
Dockerfile only if the project needs something special; Clank then uses yours.`,
	Args: cobra.NoArgs,
	RunE: runInit,
}

type initResult struct {
	Framework string `json:"framework"`
	Port      int    `json:"port"`
	Path      string `json:"path"`
	Created   bool   `json:"created"`
}

func runInit(cmd *cobra.Command, args []string) error {
	dir, err := os.Getwd()
	if err != nil {
		return fmt.Errorf("getting current directory: %w", err)
	}

	detected := initdetect.Detect(dir)
	if detected.Framework == "" {
		return fmt.Errorf("could not tell how to build this project\n\n" +
			"Clank looks for a Dockerfile, package.json with a \"build\" or \"start\" script,\n" +
			"requirements.txt, pyproject.toml, or index.html in the current directory.\n" +
			"Run this from the app's directory, or add a Dockerfile")
	}
	if cmd.Flags().Changed("port") {
		detected.Port, _ = cmd.Flags().GetInt("port")
	}
	if detected.Port != 0 && (detected.Port < 1 || detected.Port > 65535) {
		return fmt.Errorf("--port must be between 1 and 65535")
	}

	result := initResult{Framework: detected.Framework, Port: detected.Port, Path: filepath.Join(dir, "clank.toml")}
	// O_EXCL: never overwrite an existing file.
	f, err := os.OpenFile(result.Path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0644)
	switch {
	case err == nil:
		_, writeErr := f.WriteString(initConfigTOML(detected.Port))
		if closeErr := f.Close(); writeErr == nil {
			writeErr = closeErr
		}
		if writeErr != nil {
			return fmt.Errorf("writing clank.toml: %w", writeErr)
		}
		result.Created = true
	case !os.IsExist(err):
		return fmt.Errorf("creating clank.toml: %w", err)
	}

	if output.IsJSON() {
		return output.JSON(result)
	}

	fmt.Printf("Detected: %s\n", detected.Framework)
	if result.Created {
		fmt.Println("Created clank.toml")
	} else {
		fmt.Println("clank.toml already exists, left unchanged.")
	}
	fmt.Println()
	fmt.Println("Next steps:")
	fmt.Println("  1. Commit clank.toml and push to GitHub")
	fmt.Println("  2. clank services create --project <project> --name <name> --repo <owner/repo> --server <server>")
	fmt.Println("  3. clank deploy <name>")
	return nil
}

func initConfigTOML(port int) string {
	var b strings.Builder
	b.WriteString("# Clank deployment configuration. Docs: https://docs.clank.host\n\n[service]\n")
	if port != 0 {
		fmt.Fprintf(&b, "port = %d\n", port)
	} else {
		b.WriteString("# port = 8080\n")
	}
	b.WriteString("# Leave unset to let Clank find a working path.\n# health_check_path = \"/health\"\n")
	b.WriteString("\n# [env]\n# required = [\"DATABASE_URL\"]\n")
	return b.String()
}

func init() {
	initCmd.Flags().Int("port", 0, "port the app listens on (default: detected)")
	rootCmd.AddCommand(initCmd)
}
