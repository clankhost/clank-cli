package cmd

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/clankhost/clank-cli/internal/api"
	"github.com/clankhost/clank-cli/internal/bundle"
	"github.com/clankhost/clank-cli/internal/initdetect"
	"github.com/clankhost/clank-cli/internal/output"
	"github.com/spf13/cobra"
)

var shipCmd = &cobra.Command{
	Use:   "ship [directory]",
	Short: "Deploy the current folder and print its URL",
	Long: `Upload a project folder, build it on your server and print the live URL.

Nothing has to be committed or pushed, so this works with any Git host or none.
Run it again to deploy changes: the service is remembered in .clank/link.json.

Files ignored by .gitignore are not uploaded. Neither are files that look like
secrets (.env, *.pem, *.key), even when committed; pass --env-file to set
environment variables from a .env file.

Each deployment starts with a fresh copy of the app. If it saves files or a
SQLite database, keep that folder with --volume, such as --volume /app/data.
It stays set for later deployments.

--plan shows what would happen and what is missing, and changes nothing.

Exit codes: 0 live, 1 failed, 2 timed out.`,
	Example: `  clank ship --plan -o json
  clank ship
  clank ship --volume /app/data
  clank ship --name api --project shop --server home --env-file .env`,
	Args: cobra.MaximumNArgs(1),
	RunE: runShip,
}

// shipLink remembers which service a folder deploys to.
type shipLink struct {
	BaseURL   string `json:"base_url"`
	ServiceID string `json:"service_id"`
}

type shipTarget struct {
	ID     string `json:"id,omitempty"`
	Name   string `json:"name"`
	Exists bool   `json:"exists"`
}

// shipNeed is something that is missing. Blocking needs stop a deploy.
type shipNeed struct {
	Code     string   `json:"code"`
	Message  string   `json:"message"`
	Fix      string   `json:"fix"`
	Who      string   `json:"who"` // "agent" or "human"
	Blocking bool     `json:"blocking"`
	Names    []string `json:"names,omitempty"`
}

type shipPlan struct {
	Ready     bool       `json:"ready"`
	Directory string     `json:"directory"`
	Framework string     `json:"framework,omitempty"`
	Project   shipTarget `json:"project"`
	Service   shipTarget `json:"service"`
	Server    shipTarget `json:"server"`
	Files     int        `json:"files"`
	Bytes     int64      `json:"bytes"`
	Volumes   []string   `json:"volumes"` // folders kept across deployments
	Skipped   []string   `json:"skipped_secrets"`
	Needs     []shipNeed `json:"needs"`

	mounts     []api.VolumeMount // already on the service
	newVolumes []string
	replicas   int
	limitedKey bool
	bundle     *bundle.Bundle
	vars       []api.EnvVarCreateRequest
}

type shipResult struct {
	ServiceID    string   `json:"service_id"`
	DeploymentID string   `json:"deployment_id"`
	Status       string   `json:"status"`
	URL          string   `json:"url"`
	Verified     bool     `json:"verified"` // the URL answered from this machine
	Note         string   `json:"note,omitempty"`
	Files        int      `json:"files"`
	Skipped      []string `json:"skipped_secrets"`
	ErrorMessage string   `json:"error_message,omitempty"`
	LogTail      []string `json:"log_tail,omitempty"`
}

func shipError(errType, msg, hint string) error {
	return &codedError{exitError{1, msg}, errType, hint}
}

func (p *shipPlan) need(n shipNeed) {
	p.Needs = append(p.Needs, n)
	if n.Blocking {
		p.Ready = false
	}
}

func runShip(cmd *cobra.Command, args []string) error {
	dir := "."
	if len(args) == 1 {
		dir = args[0]
	}
	dir, err := filepath.Abs(dir)
	if err != nil {
		return err
	}
	if info, err := os.Stat(dir); err != nil || !info.IsDir() {
		return shipError("NOT_A_DIRECTORY", dir+" is not a directory", "")
	}

	client := newClient()
	plan, err := buildShipPlan(cmd, client, dir)
	if err != nil {
		return err
	}
	if planOnly, _ := cmd.Flags().GetBool("plan"); planOnly {
		if output.IsJSON() {
			return output.JSON(plan)
		}
		printShipPlan(plan)
		return nil
	}
	for _, n := range plan.Needs {
		if n.Blocking {
			return shipError(n.Code, n.Message, n.Fix)
		}
		say("Note: %s %s\n", n.Message, n.Fix)
	}
	return ship(cmd, client, plan)
}

// say prints progress, which -o json leaves out.
func say(format string, args ...any) {
	if !output.IsJSON() {
		fmt.Printf(format, args...)
	}
}

// buildShipPlan works out the whole deploy without changing anything.
func buildShipPlan(cmd *cobra.Command, client *api.Client, dir string) (*shipPlan, error) {
	flag := func(name string) string { v, _ := cmd.Flags().GetString(name); return strings.TrimSpace(v) }
	p := &shipPlan{Ready: true, Directory: dir, Volumes: []string{}, Skipped: []string{}, Needs: []shipNeed{}}

	p.Framework = initdetect.Detect(dir).Framework
	if p.Framework == "" {
		p.need(shipNeed{
			Code: "NOT_DETECTED", Who: "agent", Blocking: true,
			Message: "Clank cannot tell how to build this folder.",
			Fix: "Run this in the app's folder, or add a Dockerfile. Clank looks for package.json with a " +
				"build or start script, requirements.txt, pyproject.toml, go.mod, Cargo.toml, Gemfile or index.html.",
		})
	}
	if data, err := os.ReadFile(filepath.Join(dir, "clank.toml")); err == nil {
		if _, errs := parseAndValidateClankToml(data); len(errs) > 0 {
			p.need(shipNeed{
				Code: "INVALID_CLANK_TOML", Who: "agent", Blocking: true,
				Message: "clank.toml is not valid: " + strings.Join(errs, "; "), Fix: "Correct clank.toml.",
			})
		}
	}

	files, err := bundle.Scan(dir)
	if err != nil {
		return nil, err
	}
	p.bundle, p.Files, p.Bytes = files, len(files.Files), files.Bytes
	p.Skipped = append(p.Skipped, files.Skipped...)

	if err := p.findTargets(client, flag("project"), flag("name"), flag("server")); err != nil {
		return nil, err
	}
	p.checkPlanLimits(client)
	volumes, _ := cmd.Flags().GetStringArray("volume")
	p.planVolumes(volumes)

	if path := flag("env-file"); path != "" {
		if p.vars, err = parseEnvFile(path); err != nil {
			return nil, err
		}
		for i := range p.vars {
			p.vars[i].IsSecret = true
		}
	}
	return p, p.findMissingEnv(client, dir)
}

// findTargets decides which project, service and server to use.
func (p *shipPlan) findTargets(client *api.Client, project, name, server string) error {
	folder := shipName(filepath.Base(p.Directory))

	// Calling the API first turns a missing login into its own clear error.
	me, err := api.Me(client)
	if err != nil {
		return err
	}
	projects, err := api.ListProjects(client)
	if err != nil {
		return err
	}
	p.limitedKey = me.AccessKey != nil
	if me.AccessKey != nil && me.AccessKey.AccessLevel == "read" {
		p.need(shipNeed{
			Code: "READ_ONLY_KEY", Who: "human", Blocking: true,
			Message: "This access key can only view its project.",
			Fix:     "Ask for a key that can deploy.",
		})
	}

	var existing *api.Service
	if link := readShipLink(p.Directory); link != nil && link.BaseURL == client.BaseURL && project == "" && name == "" {
		svc, err := api.GetService(client, link.ServiceID)
		var apiErr *api.APIError
		switch {
		case err == nil:
			existing = svc
		case !errors.As(err, &apiErr) || (apiErr.StatusCode != 404 && apiErr.StatusCode != 403):
			return err
		}
	}

	if existing != nil {
		p.Project = shipTarget{ID: existing.ProjectID, Exists: true}
		for _, pr := range projects {
			if pr.ID == existing.ProjectID {
				p.Project.Name = pr.Name
			}
		}
	} else {
		p.Project.Name = firstNonEmpty(project, folder)
		p.Service.Name = firstNonEmpty(name, folder)
		for _, pr := range projects {
			if pr.ID == p.Project.Name || strings.EqualFold(pr.Slug, p.Project.Name) || strings.EqualFold(pr.Name, p.Project.Name) {
				if p.Project.Exists {
					return shipError("AMBIGUOUS_PROJECT", fmt.Sprintf("more than one project matches %q", p.Project.Name), "Pass the project ID with --project.")
				}
				p.Project = shipTarget{ID: pr.ID, Name: pr.Name, Exists: true}
			}
		}
		if !p.Project.Exists {
			// A limited key cannot create a project, but it already has one.
			if me.AccessKey != nil && len(projects) == 1 {
				if project == "" {
					p.Project = shipTarget{ID: projects[0].ID, Name: projects[0].Name, Exists: true}
				} else {
					p.need(shipNeed{
						Code: "PROJECT_NOT_ALLOWED", Who: "human", Blocking: true,
						Message: fmt.Sprintf("This access key only covers the project %q.", projects[0].Name),
						Fix:     fmt.Sprintf("Leave out --project, or ask for a key for %q.", project),
					})
				}
			}
		}
		if p.Project.Exists {
			services, err := api.ListServices(client, p.Project.ID)
			if err != nil {
				return err
			}
			for i, s := range services {
				if strings.EqualFold(s.Slug, p.Service.Name) || strings.EqualFold(s.Name, p.Service.Name) {
					existing = &services[i]
				}
			}
		}
	}

	if existing != nil {
		p.Service = shipTarget{ID: existing.ID, Name: existing.Name, Exists: true}
		p.mounts = existing.VolumeMounts
		p.replicas = existing.Replicas
		if !existing.UsesUploadedSource() {
			p.need(shipNeed{
				Code: "SERVICE_NOT_UPLOADED", Who: "agent", Blocking: true,
				Message: fmt.Sprintf("The service %q exists and does not build from uploaded files.", existing.Name),
				Fix:     fmt.Sprintf("Deploy it with 'clank deploy %s', or pass --name to create a separate service.", existing.Slug),
			})
		}
	}
	return p.findServer(client, existing, server)
}

// checkPlanLimits warns when the team's plan has no room for a new project or
// service. The server enforces the limits, so an answer it cannot give here is
// not an error.
func (p *shipPlan) checkPlanLimits(client *api.Client) {
	if p.Service.Exists || p.limitedKey { // a limited key may not read the plan
		return
	}
	plan, err := api.GetPlanUsage(client)
	if err != nil {
		return
	}
	full := func(what, reuse string, used int, limit *int) {
		if limit == nil || used < *limit {
			return
		}
		p.need(shipNeed{
			Code: "PLAN_LIMIT", Who: "human", Blocking: true,
			Message: fmt.Sprintf("This team already uses %d of the %d %s on its plan.", used, *limit, what),
			Fix:     "Ask the user to upgrade the plan or delete something they no longer need, or pass " + reuse + ".",
		})
	}
	// Services first: a plain ship reports one problem, and another project
	// would not make room for a service.
	full("services", "--project and --name to update an existing service", plan.Usage.Services, plan.Limits.MaxServices)
	if !p.Project.Exists {
		full("projects", "--project to use an existing project", plan.Usage.Projects, plan.Limits.MaxProjects)
	}
}

// maxVolumes is the most volumes the API accepts for one service.
const maxVolumes = 10

// planVolumes adds the --volume folders to the ones the service already keeps.
func (p *shipPlan) planVolumes(wanted []string) {
	for _, m := range p.mounts {
		p.Volumes = append(p.Volumes, path.Clean(m.MountPath))
	}
	for _, raw := range wanted {
		raw = strings.TrimSpace(raw)
		folder := path.Clean(raw)
		switch {
		case !strings.HasPrefix(raw, "/") || strings.ContainsAny(raw, ":\\"):
			p.need(shipNeed{
				Code: "INVALID_VOLUME", Who: "agent", Blocking: true,
				Message: fmt.Sprintf("--volume %q is not a full path inside the container.", raw),
				Fix:     "Use a path such as /app/data. In Git Bash on Windows, write //app/data.",
			})
		case folder == "/" || folder == "/app":
			p.need(shipNeed{
				Code: "INVALID_VOLUME", Who: "agent", Blocking: true,
				Message: fmt.Sprintf("--volume %s would also keep the app's old code.", folder),
				Fix:     "Save data in its own folder, such as /app/data, and pass that.",
			})
		case systemFolder.MatchString(folder):
			p.need(shipNeed{
				Code: "INVALID_VOLUME", Who: "agent", Blocking: true,
				Message: fmt.Sprintf("--volume %s is a system folder.", folder),
				Fix:     "Save data in the app's own folder, such as /app/data, and pass that.",
			})
		case !slices.Contains(p.Volumes, folder):
			p.Volumes = append(p.Volumes, folder)
			p.newVolumes = append(p.newVolumes, folder)
		}
	}
	if len(p.newVolumes) > 0 && len(p.Volumes) > maxVolumes {
		p.need(shipNeed{
			Code: "INVALID_VOLUME", Who: "agent", Blocking: true,
			Message: fmt.Sprintf("That makes %d volumes, and a service can have %d.", len(p.Volumes), maxVolumes),
			Fix:     "Keep data in fewer folders. One volume also covers the folders inside it.",
		})
	}
	if len(p.newVolumes) > 0 && p.replicas > 1 {
		p.need(shipNeed{
			Code: "VOLUME_NOT_ALLOWED", Who: "human", Blocking: true,
			Message: fmt.Sprintf("This service runs %d copies, and a service that keeps data can only run one.", p.replicas),
			Fix:     "Ask the user to set it to one copy, or save the data in a database.",
		})
	}
	if len(p.newVolumes) > 0 && p.limitedKey {
		p.need(shipNeed{
			Code: "VOLUME_NOT_ALLOWED", Who: "human", Blocking: true,
			Message: "This access key cannot add storage to a service.",
			Fix:     "Ask the user to add " + strings.Join(p.newVolumes, ", ") + " under Persistent Storage in the service's settings, or to run this with their own login.",
		})
	}
}

// addVolumes returns the service's volumes with the new folders added. The
// service ID in the name keeps a new service from picking up the data of a
// deleted one that had the same name. "vol" keeps the ID away from the
// server's reserved names, such as "clank-ca".
func addVolumes(serviceID string, mounts []api.VolumeMount, folders []string) []api.VolumeMount {
	mounts = slices.Clone(mounts)
	for _, folder := range folders {
		base := "clank-vol-" + serviceID + "-" + strings.Trim(volumeNameUnsafe.ReplaceAllString(folder, "-"), "-.")
		name := base[:min(len(base), 200)]
		for n := 2; slices.ContainsFunc(mounts, func(m api.VolumeMount) bool { return m.Name == name }); n++ {
			name = fmt.Sprintf("%s-%d", base[:min(len(base), 200)], n)
		}
		mounts = append(mounts, api.VolumeMount{Name: name, MountPath: folder})
	}
	return mounts
}

// The server refuses volumes in these folders.
var systemFolder = regexp.MustCompile(`^/(var/run|proc|sys|dev|etc|root|boot|lib|sbin|bin)(/|$)`)

// Everything outside this set becomes "-", including dots, so ".." cannot occur.
var volumeNameUnsafe = regexp.MustCompile(`[^a-zA-Z0-9_]+`)

func (p *shipPlan) findServer(client *api.Client, existing *api.Service, server string) error {
	servers, err := api.ListServers(client)
	if err != nil {
		return err
	}
	if existing != nil && existing.ServerID != nil {
		if server != "" {
			id, err := resolveServerID(client, server)
			if err != nil {
				return err
			}
			if id != *existing.ServerID {
				p.need(shipNeed{
					Code: "SERVER_MISMATCH", Who: "human", Blocking: true,
					Message: fmt.Sprintf("The service %q already runs on another server.", existing.Name),
					Fix:     "Leave out --server, or pass --name to create a separate service.",
				})
			}
		}
		server = *existing.ServerID
	}

	var match *api.Server
	var online []string
	if server != "" {
		id, err := resolveServerID(client, server)
		if err != nil {
			return err
		}
		for i, s := range servers {
			if s.ID == id {
				match = &servers[i]
			}
		}
		if match == nil {
			return shipError("SERVER_NOT_FOUND", fmt.Sprintf("server %q not found", server), "Run 'clank servers list'.")
		}
	} else {
		for i, s := range servers {
			if s.Status == "online" {
				online = append(online, s.Name)
				match = &servers[i]
			}
		}
	}

	switch {
	case server == "" && len(online) == 0:
		fix := "Start the agent on one of your servers; see 'clank servers list'."
		if len(servers) == 0 {
			fix = "Run 'clank servers add <name>', then run the command it prints on that server."
		}
		p.need(shipNeed{Code: "NO_SERVER", Who: "human", Blocking: true, Message: "No connected server.", Fix: fix})
		return nil
	case server == "" && len(online) > 1:
		p.need(shipNeed{
			Code: "CHOOSE_SERVER", Who: "human", Blocking: true, Names: online,
			Message: "More than one server is connected: " + strings.Join(online, ", ") + ".",
			Fix:     "Ask which one to use, then pass --server.",
		})
		return nil
	case match.Status != "online":
		p.need(shipNeed{
			Code: "SERVER_OFFLINE", Who: "human", Blocking: true,
			Message: fmt.Sprintf("The server %q is not connected (status: %s).", match.Name, match.Status),
			Fix:     "Start the Clank agent on that server.",
		})
	}
	p.Server = shipTarget{ID: match.ID, Name: match.Name, Exists: true}
	return nil
}

var envExampleFiles = []string{".env.example", ".env.sample", ".env.template"}

// findMissingEnv compares .env.example with the variables that will be set.
func (p *shipPlan) findMissingEnv(client *api.Client, dir string) error {
	var wanted []api.EnvVarCreateRequest
	source := ""
	for _, name := range envExampleFiles {
		vars, err := parseEnvFile(filepath.Join(dir, name))
		if err == nil {
			wanted, source = vars, name
			break
		}
	}
	if len(wanted) == 0 {
		return nil
	}
	have := map[string]bool{"PORT": true}
	for _, v := range p.vars {
		have[v.Key] = true
	}
	if p.Service.Exists {
		vars, err := api.ListEnvVars(client, p.Service.ID)
		if err != nil {
			return err
		}
		for _, v := range vars {
			have[v.Key] = true
		}
	}
	var missing []string
	for _, v := range wanted {
		if !have[v.Key] {
			have[v.Key] = true
			missing = append(missing, v.Key)
		}
	}
	if len(missing) > 0 {
		p.need(shipNeed{
			Code: "ENV_NOT_SET", Who: "human", Names: missing,
			Message: fmt.Sprintf("%s lists variables that are not set: %s.", source, strings.Join(missing, ", ")),
			Fix:     "If the app needs them, put the values in a .env file and pass --env-file .env.",
		})
	}
	return nil
}

func ship(cmd *cobra.Command, client *api.Client, p *shipPlan) error {
	timeout, _ := cmd.Flags().GetInt("timeout")

	if !p.Project.Exists {
		project, err := api.CreateProject(client, p.Project.Name, "")
		if err != nil {
			return err
		}
		p.Project.ID = project.ID
		say("Created project %s\n", project.Name)
	}
	if !p.Service.Exists {
		service, err := api.CreateService(client, p.Project.ID, api.CreateServiceRequest{
			Name: p.Service.Name, UploadSource: true, ServerID: p.Server.ID,
		})
		if err != nil {
			return err
		}
		p.Service.ID = service.ID
		say("Created service %s on %s\n", service.Name, p.Server.Name)
	}
	// Saved before anything can fail, so a retry reuses the service.
	if err := writeShipLink(p.Directory, shipLink{client.BaseURL, p.Service.ID}); err != nil {
		fmt.Fprintf(os.Stderr, "Warning: could not save .clank/link.json: %v\n", err)
	}

	if len(p.newVolumes) > 0 {
		mounts := addVolumes(p.Service.ID, p.mounts, p.newVolumes)
		if _, err := api.UpdateService(client, p.Service.ID, api.UpdateServiceRequest{VolumeMounts: mounts}); err != nil {
			return fmt.Errorf("could not keep %s across deployments: %w", strings.Join(p.newVolumes, ", "), err)
		}
		say("Keeping %s across deployments\n", strings.Join(p.newVolumes, ", "))
	}

	if len(p.vars) > 0 {
		created, updated, _, err := upsertServiceEnvVars(client, p.Service.ID, p.vars, true)
		if err != nil {
			return err
		}
		say("Set %d environment variables\n", created+updated)
	}

	say("Uploading %d files (%s)...\n", p.Files, formatBytes(p.Bytes))
	for _, name := range p.Skipped {
		say("  not uploaded, looks like a secret: %s\n", name)
	}
	upload, err := api.UploadSource(client, p.Service.ID, commitMessage(p.Directory), p.bundle.Write)
	if err != nil {
		return err
	}
	if upload.UnsupportedReason != nil {
		return shipError("UNSUPPORTED_PROJECT", "Clank cannot deploy this project: "+*upload.UnsupportedReason, "")
	}

	deployment, err := api.TriggerDeployWithOptions(client, p.Service.ID, api.DeployRequest{})
	if err != nil {
		if api.IsConflict(err) {
			return shipError("DEPLOY_IN_PROGRESS", "a deployment is already in progress for this service",
				"Wait for it to finish, then run 'clank ship' again.")
		}
		return err
	}
	final, code := waitForDeployment(client, deployment.ID, timeout, output.IsJSON())
	if final == nil {
		final = deployment
	}
	result := shipResult{
		ServiceID: p.Service.ID, DeploymentID: final.ID, Status: final.Status,
		Files: upload.Files, Skipped: p.Skipped,
	}
	if code != 0 {
		return reportShipFailure(client, final, code, timeout, result)
	}

	if result.URL, err = serviceURL(client, p.Service.ID); err != nil {
		return err
	}
	switch {
	case result.URL == "":
		result.Note = "The service is running but has no URL. Add one with 'clank endpoints create " + p.Service.ID + "'."
	case checkURL(result.URL):
		result.Verified = true
	default:
		result.Note = "The deployment is active, but the URL did not answer from this machine. " +
			"It may only be reachable from the server's own network."
	}
	if output.IsJSON() {
		return output.JSON(result)
	}
	if result.URL != "" {
		fmt.Printf("\nLive at %s\n", result.URL)
	}
	if result.Note != "" {
		fmt.Println(result.Note)
	}
	return nil
}

func reportShipFailure(client *api.Client, dep *api.Deployment, code, timeout int, result shipResult) error {
	if dep.ErrorMessage != nil {
		result.ErrorMessage = *dep.ErrorMessage
	}
	if lines, err := api.DeploymentLogs(client, dep.ID); err == nil {
		result.LogTail = lines[max(0, len(lines)-60):]
	}
	if output.IsJSON() {
		_ = output.JSON(result)
	} else {
		for _, line := range result.LogTail {
			fmt.Fprintln(os.Stderr, "  "+line)
		}
	}
	errType, hint := classifyShipFailure(dep.Status, result.ErrorMessage, code)
	return &codedError{exitError{code, waitError(dep, code, timeout).Error()}, errType, hint}
}

func classifyShipFailure(status, message string, code int) (errType, hint string) {
	lower := strings.ToLower(message)
	switch {
	case code == 130:
		return "INTERRUPTED", ""
	case code == 2 && status == "pending":
		return "SERVER_NOT_RESPONDING", "Check that the agent is running: 'clank servers list'."
	case code == 2:
		return "TIMED_OUT", "The deployment continues. Check it with 'clank deployments info', or raise --timeout."
	case strings.Contains(lower, "build failed"), strings.Contains(lower, "clone failed"):
		return "BUILD_FAILED", "Read log_tail, fix the code or add a Dockerfile, and run 'clank ship' again."
	case strings.Contains(lower, "health"):
		return "HEALTH_CHECK_FAILED", "The app must listen on 0.0.0.0, on the port set in clank.toml. Clank sets $PORT only for Node.js servers it builds without a Dockerfile."
	default:
		return "DEPLOY_FAILED", "Read log_tail, then run 'clank ship' again."
	}
}

// urlCheckDelay and urlCheckTries give the proxy and its certificate time to
// come up (overridable in tests).
var (
	urlCheckDelay = 2 * time.Second
	urlCheckTries = 8
)

// checkURL reports whether the app itself answers at url.
func checkURL(url string) bool {
	client := &http.Client{Timeout: 5 * time.Second}
	timeouts := 0
	for i := 0; i < urlCheckTries; i++ {
		if i > 0 {
			time.Sleep(urlCheckDelay)
		}
		resp, err := client.Get(url)
		if err != nil {
			// Nothing answers at all, as with a private address on another network.
			var netErr net.Error
			if errors.As(err, &netErr) && netErr.Timeout() {
				if timeouts++; timeouts == 2 {
					return false
				}
			}
			continue
		}
		body, _ := io.ReadAll(io.LimitReader(resp.Body, 64))
		resp.Body.Close()
		// Traefik's own 404 means the route is not up; an API may well return 404 for "/".
		noRoute := resp.StatusCode == 404 && strings.TrimSpace(string(body)) == "404 page not found"
		if resp.StatusCode < 500 && !noRoute {
			return true
		}
	}
	return false
}

// commitMessage records which code was uploaded.
func commitMessage(dir string) string {
	run := func(args ...string) (string, error) {
		out, err := exec.Command("git", append([]string{"-C", dir}, args...)...).Output()
		return strings.TrimSpace(string(out)), err
	}
	sha, err := run("rev-parse", "--short", "HEAD")
	if err != nil || sha == "" {
		return "Uploaded with clank ship"
	}
	if changes, err := run("status", "--porcelain", "--", "."); err == nil && changes != "" {
		return "Uploaded with clank ship from " + sha + " with uncommitted changes"
	}
	return "Uploaded with clank ship from " + sha
}

func linkPath(dir string) string { return filepath.Join(dir, ".clank", "link.json") }

func readShipLink(dir string) *shipLink {
	data, err := os.ReadFile(linkPath(dir))
	if err != nil {
		return nil
	}
	var link shipLink
	if json.Unmarshal(data, &link) != nil || !isUUID(link.ServiceID) {
		return nil
	}
	return &link
}

func writeShipLink(dir string, link shipLink) error {
	folder := filepath.Dir(linkPath(dir))
	if err := os.MkdirAll(folder, 0o755); err != nil {
		return err
	}
	// Keeps the folder out of git without touching the project's .gitignore.
	if err := os.WriteFile(filepath.Join(folder, ".gitignore"), []byte("*\n"), 0o644); err != nil {
		return err
	}
	data, err := json.MarshalIndent(link, "", "  ")
	if err != nil {
		return err
	}
	return os.WriteFile(linkPath(dir), append(data, '\n'), 0o644)
}

var notNameChars = regexp.MustCompile(`[^a-z0-9]+`)

// shipName turns a folder name into a service name.
func shipName(folder string) string {
	name := strings.Trim(notNameChars.ReplaceAllString(strings.ToLower(folder), "-"), "-")
	return firstNonEmpty(name, "app")
}

func firstNonEmpty(values ...string) string {
	for _, v := range values {
		if v != "" {
			return v
		}
	}
	return ""
}

func printShipPlan(p *shipPlan) {
	state := func(t shipTarget) string {
		if t.Name == "" {
			return "-"
		}
		if t.Exists {
			return t.Name
		}
		return t.Name + " (new)"
	}
	fmt.Printf("Folder:   %s (%s)\n", p.Directory, firstNonEmpty(p.Framework, "unknown"))
	fmt.Printf("Project:  %s\nService:  %s\nServer:   %s\n", state(p.Project), state(p.Service), state(p.Server))
	if len(p.Volumes) > 0 {
		fmt.Printf("Kept:     %s\n", strings.Join(p.Volumes, ", "))
	}
	fmt.Printf("Upload:   %d files, %s\n", p.Files, formatBytes(p.Bytes))
	for _, name := range p.Skipped {
		fmt.Printf("  not uploaded, looks like a secret: %s\n", name)
	}
	for _, n := range p.Needs {
		label := "Note"
		if n.Blocking {
			label = "Missing"
		}
		fmt.Printf("%s: %s %s\n", label, n.Message, n.Fix)
	}
	if p.Ready {
		fmt.Println("Ready. Run 'clank ship' to deploy.")
	}
}

func init() {
	shipCmd.Flags().Bool("plan", false, "show what would happen and what is missing, without changing anything")
	shipCmd.Flags().String("project", "", "project name or ID (default: the folder name; created if missing)")
	shipCmd.Flags().String("name", "", "service name (default: the folder name)")
	shipCmd.Flags().String("server", "", "server name or ID (default: the only connected server)")
	shipCmd.Flags().String("env-file", "", "set environment variables from this file, as secrets")
	shipCmd.Flags().StringArray("volume", nil, "keep this folder across deployments, such as /app/data (repeatable)")
	shipCmd.Flags().Int("timeout", 900, "seconds to wait for the deployment")
	rootCmd.AddCommand(shipCmd)
}
