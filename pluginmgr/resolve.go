package pluginmgr

import (
	"fmt"
	"net/url"
	"path"
	"slices"
	"strings"
	"unicode"
)

// resolveSource parses a plugin source string into a download URL and plugin name.
//
// Supported formats:
//
//	user/repo             -> GitHub (HEAD)
//	user/repo@v1.0        -> GitHub (tag)
//	gitlab:user/repo      -> GitLab (HEAD)
//	gitlab:user/repo@v1.0 -> GitLab (tag)
//	gitlab:group/subgroup/repo -> GitLab, a repository in a subgroup
//	codeberg:user/repo    -> Codeberg (HEAD)
//	codeberg:user/repo@v1 -> Codeberg (tag)
//	https://example.com/plugin.wasm -> raw URL
//	https://github.com/user/repo    -> the source of the web page
func resolveSource(source string) (urls []string, name string, err error) {
	// Raw URL.
	if strings.HasPrefix(source, "http://") || strings.HasPrefix(source, "https://") {
		if strings.IndexFunc(source, unicode.IsControl) >= 0 {
			return nil, "", fmt.Errorf("invalid URL %q: contains control characters", printable(source))
		}
		u, err := url.Parse(source)
		if err != nil {
			return nil, "", fmt.Errorf("invalid URL: %w", err)
		}
		if u.Host == "" {
			return nil, "", fmt.Errorf("invalid URL %q: missing host", printable(source))
		}
		if page := webPage(u); page != "" {
			return resolveSource(page)
		}
		base := path.Base(u.Path)
		name = strings.TrimSuffix(base, ".wasm")
		if name == "" || name == "." || name == ".." || name == "/" {
			return nil, "", fmt.Errorf("cannot derive a plugin name from URL %q; it should end in <name>.wasm", printable(source))
		}
		return []string{source}, name, nil
	}

	// Detect forge prefix.
	forge := "github"
	repo := source
	if prefix, rest, ok := strings.Cut(source, ":"); ok {
		switch prefix {
		case "gitlab", "codeberg":
			forge = prefix
			repo = rest
		default:
			return nil, "", fmt.Errorf("unknown forge prefix %q (supported: gitlab, codeberg)", printable(prefix))
		}
	}

	// Split repo@tag.
	ref := ""
	if r, tag, ok := strings.Cut(repo, "@"); ok {
		if tag == "" {
			return nil, "", fmt.Errorf("empty ref in source %q", printable(source))
		}
		repo = r
		ref = tag
	}

	// Validate user/repo format. Only GitLab has subgroups.
	parts := strings.Split(repo, "/")
	last := len(parts) - 1
	if last < 1 || last > 1 && forge != "gitlab" || slices.Contains(parts, "") {
		return nil, "", fmt.Errorf("invalid source %q (expected user/repo)", printable(source))
	}
	owner, repoName := strings.Join(parts[:last], "/"), parts[last]
	for _, part := range parts[:last] {
		if err := validateForgeSegment("owner", part); err != nil {
			return nil, "", err
		}
	}
	if err := validateForgeSegment("repo", repoName); err != nil {
		return nil, "", err
	}
	if ref != "" {
		if err := validateForgeSegment("ref", ref); err != nil {
			return nil, "", err
		}
	}

	// Convention: repos are named cliamp-plugin-<name> with entry point <name>.wasm.
	short := strings.TrimPrefix(repoName, "cliamp-plugin-")
	if strings.EqualFold(owner, "cliamp") && forge == "github" {
		short = strings.TrimPrefix(short, "provider-")
	}
	if err := validateForgeSegment("entrypoint", short); err != nil {
		return nil, "", err
	}

	u, err := buildForgeURL(forge, owner, repoName, ref, short)
	if err != nil {
		return nil, "", err
	}
	return []string{u}, short, nil
}

// webPage returns the source of a web page on GitHub, GitLab or Codeberg. The
// page of a repository or a tag gives the short form. The page of a module
// gives the address of the file. Any other address gives "".
func webPage(u *url.URL) string {
	host := strings.TrimPrefix(strings.ToLower(u.Host), "www.")
	prefix, ok := map[string]string{"github.com": "", "gitlab.com": "gitlab:", "codeberg.org": "codeberg:"}[host]
	parts := strings.Split(strings.Trim(u.EscapedPath(), "/"), "/")
	if !ok || len(parts) < 2 {
		return ""
	}
	end := 2 // user/repo. On GitLab, the repository can be in a subgroup.
	for host == "gitlab.com" && end < len(parts) && !slices.Contains([]string{"-", "blob", "raw", "tree"}, parts[end]) {
		end++
	}
	repo, page := strings.TrimSuffix(strings.Join(parts[:end], "/"), ".git"), parts[end:]
	files := "https://" + host + "/" + repo
	if len(page) > 0 && page[0] == "-" { // GitLab
		page = page[1:]
		files += "/-"
	}
	switch {
	case len(page) == 0 && strings.HasSuffix(repo, ".wasm"):
		return "" // a file outside the repository, such as an upload
	case len(page) == 0:
		return prefix + repo
	case (page[0] == "blob" || page[0] == "src") && strings.HasSuffix(u.Path, ".wasm"):
		return files + "/raw/" + strings.Join(page[1:], "/")
	case slices.Contains([]string{"tree", "tags", "src/tag", "releases/tag"}, strings.Join(page[:len(page)-1], "/")):
		tag, _ := url.PathUnescape(page[len(page)-1]) // the page of the tag v1+2 is v1%2B2
		return prefix + repo + "@" + tag
	}
	return ""
}

// validateForgeSegment rejects path traversal, query or fragment separators,
// whitespace, and control characters in a forge URL segment.
func validateForgeSegment(label, seg string) error {
	if seg == "" || seg == "." || seg == ".." || strings.Contains(seg, "..") {
		return fmt.Errorf("invalid %s %q", label, printable(seg))
	}
	for _, r := range seg {
		if r == '/' || r == '\\' || r == '?' || r == '#' || unicode.IsControl(r) || unicode.IsSpace(r) {
			return fmt.Errorf("invalid %s %q", label, printable(seg))
		}
	}
	return nil
}

func buildForgeURL(forge, owner, repo, ref, entrypoint string) (string, error) {
	escapedOwner := (&url.URL{Path: owner}).EscapedPath()
	escapedRepo := url.PathEscape(repo)
	escapedEntry := url.PathEscape(entrypoint)

	var base string
	switch forge {
	case "github":
		if ref == "" {
			ref = "HEAD"
		}
		base = fmt.Sprintf("https://raw.githubusercontent.com/%s/%s/%s", escapedOwner, escapedRepo, url.PathEscape(ref))
	case "gitlab":
		if ref == "" {
			ref = "HEAD"
		}
		base = fmt.Sprintf("https://gitlab.com/%s/%s/-/raw/%s", escapedOwner, escapedRepo, url.PathEscape(ref))
	case "codeberg":
		if ref == "" {
			base = fmt.Sprintf("https://codeberg.org/%s/%s/raw/branch/HEAD", escapedOwner, escapedRepo)
		} else {
			base = fmt.Sprintf("https://codeberg.org/%s/%s/raw/tag/%s", escapedOwner, escapedRepo, url.PathEscape(ref))
		}
	default:
		return "", fmt.Errorf("unsupported forge %q", forge)
	}

	return base + "/" + escapedEntry + ".wasm", nil
}
