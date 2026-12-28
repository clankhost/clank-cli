package cmd

import (
	"fmt"
	"regexp"
	"strings"

	"github.com/clankhost/clank-cli/internal/api"
)

var uuidRegex = regexp.MustCompile(`^[0-9a-fA-F]{8}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{12}$`)

func isUUID(s string) bool {
	return uuidRegex.MatchString(strings.TrimSpace(s))
}

// resolveProjectID resolves a project UUID, slug, name, or unique ID prefix to a project ID.
func resolveProjectID(client *api.Client, ref string) (string, error) {
	ref = strings.TrimSpace(ref)
	if ref == "" {
		return "", fmt.Errorf("project ID or slug is required")
	}
	if isUUID(ref) {
		return ref, nil
	}

	projects, err := api.ListProjects(client)
	if err != nil {
		return "", err
	}

	var named, prefixed []api.Project
	for _, p := range projects {
		// Slugs are unique within a team; names are not.
		if p.ID == ref || strings.EqualFold(p.Slug, ref) {
			return p.ID, nil
		}
		if strings.EqualFold(p.Name, ref) {
			named = append(named, p)
		} else if strings.HasPrefix(p.ID, ref) {
			prefixed = append(prefixed, p)
		}
	}

	for _, matches := range [][]api.Project{named, prefixed} {
		if len(matches) == 1 {
			return matches[0].ID, nil
		}
		if len(matches) > 1 {
			return "", fmt.Errorf("ambiguous project %q — matches multiple projects; specify the full ID", ref)
		}
	}
	return "", fmt.Errorf("project %q not found", ref)
}

// resolveServiceID resolves a service UUID, slug, name, or unique ID prefix to a service ID.
func resolveServiceID(client *api.Client, ref string) (string, error) {
	return findServiceID(client, ref, true)
}

// resolveServiceIDExact is resolveServiceID without ID-prefix matching, for
// commands that destroy data.
func resolveServiceIDExact(client *api.Client, ref string) (string, error) {
	return findServiceID(client, ref, false)
}

func findServiceID(client *api.Client, ref string, allowPrefix bool) (string, error) {
	ref = strings.TrimSpace(ref)
	if ref == "" {
		return "", fmt.Errorf("service ID or name is required")
	}
	if isUUID(ref) {
		return ref, nil
	}

	services, err := api.ListAllServices(client, "")
	if err != nil {
		return "", err
	}

	var exactMatches []api.Service
	var prefixMatches []api.Service
	for _, s := range services {
		if s.ID == ref || strings.EqualFold(s.Slug, ref) || strings.EqualFold(s.Name, ref) {
			exactMatches = append(exactMatches, s)
		} else if allowPrefix && strings.HasPrefix(s.ID, ref) {
			prefixMatches = append(prefixMatches, s)
		}
	}

	if len(exactMatches) == 1 {
		return exactMatches[0].ID, nil
	}
	if len(exactMatches) > 1 {
		return "", fmt.Errorf("ambiguous service %q — matches %d services across projects; specify the full ID", ref, len(exactMatches))
	}
	if len(prefixMatches) == 1 {
		return prefixMatches[0].ID, nil
	}
	if len(prefixMatches) > 1 {
		return "", fmt.Errorf("ambiguous service %q — matches multiple services; specify the full ID", ref)
	}
	return "", fmt.Errorf("service %q not found", ref)
}

// resolveServerID resolves a server UUID, slug, name, or unique ID prefix to a server ID.
func resolveServerID(client *api.Client, ref string) (string, error) {
	ref = strings.TrimSpace(ref)
	if ref == "" {
		return "", fmt.Errorf("server ID or name is required")
	}
	if isUUID(ref) {
		return ref, nil
	}

	servers, err := api.ListServers(client)
	if err != nil {
		return "", err
	}

	var exactMatches []api.Server
	var prefixMatches []api.Server
	for _, s := range servers {
		if s.ID == ref {
			return s.ID, nil
		}
		if strings.EqualFold(s.Slug, ref) || strings.EqualFold(s.Name, ref) {
			exactMatches = append(exactMatches, s)
		} else if strings.HasPrefix(s.ID, ref) {
			prefixMatches = append(prefixMatches, s)
		}
	}

	if len(exactMatches) == 1 {
		return exactMatches[0].ID, nil
	}
	if len(exactMatches) > 1 {
		return "", fmt.Errorf("ambiguous server %q — matches %d servers; specify the full ID", ref, len(exactMatches))
	}
	if len(prefixMatches) == 1 {
		return prefixMatches[0].ID, nil
	}
	if len(prefixMatches) > 1 {
		return "", fmt.Errorf("ambiguous server %q — matches multiple servers; specify the full ID", ref)
	}
	return "", fmt.Errorf("server %q not found", ref)
}

var (
	githubShorthand = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9-]*/[A-Za-z0-9._-]+$`)
	scpLikeRepoURL  = regexp.MustCompile(`^(?:ssh://)?git@([A-Za-z0-9.-]+)[:/](.+)$`)
)

// normalizeRepoURL turns "owner/repo" and SSH remotes into the HTTPS URLs the API accepts.
func normalizeRepoURL(repo string) string {
	repo = strings.TrimSpace(repo)
	if githubShorthand.MatchString(repo) {
		return "https://github.com/" + strings.TrimSuffix(repo, ".git")
	}
	if m := scpLikeRepoURL.FindStringSubmatch(repo); m != nil {
		return "https://" + m[1] + "/" + strings.TrimSuffix(m[2], ".git")
	}
	return repo
}
