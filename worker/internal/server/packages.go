package server

import (
	"bufio"
	"context"
	"fmt"
	"io"
	"os"
	"os/exec"
	"strings"

	"svm/pkg/execution"
)

// Each canonical name can expand to several native packages in the future.
var canonicalPackages = map[string]map[string][]string{
	"git":  {"apt": {"git"}, "dnf": {"git"}},
	"curl": {"apt": {"curl"}, "dnf": {"curl"}},
	"wget": {"apt": {"wget"}, "dnf": {"wget"}},
	"vim":  {"apt": {"vim"}, "dnf": {"vim-enhanced"}},
}

func installPackages(ctx context.Context, packages []execution.Package) (execution.Result, error) {
	manager, err := detectPackageManager()
	if err != nil {
		return execution.Result{}, err
	}
	// Resolve the entire list before running even a read-only query.
	names, err := resolvePackages(manager, packages)
	if err != nil {
		return execution.Result{}, err
	}
	installName, queryName := "apt-get", "dpkg-query"
	if manager == "dnf" {
		installName, queryName = "dnf", "rpm"
	}
	installer, err := exec.LookPath(installName)
	if err != nil {
		return execution.Result{}, fmt.Errorf("package manager %s unavailable: %w", installName, err)
	}
	query, err := exec.LookPath(queryName)
	if err != nil {
		return execution.Result{}, fmt.Errorf("package query tool %s unavailable: %w", queryName, err)
	}
	var missing []string
	for _, name := range names {
		installed, err := packageInstalled(ctx, manager, query, name)
		if err != nil {
			return execution.Result{}, err
		}
		if !installed {
			missing = append(missing, name)
		}
	}
	if len(missing) == 0 {
		return execution.Result{Stdout: "All requested packages are already installed.\n"}, nil
	}
	if os.Geteuid() != 0 {
		return execution.Result{}, fmt.Errorf("installing missing packages requires root (effective UID 0); implicit sudo is not supported")
	}
	options := []string{installer, "install", "-y"}
	var env []string
	if manager == "apt" {
		if err := validateAPTNames(ctx, missing); err != nil {
			return execution.Result{}, err
		}
		// An install-only operation must never permit dependency resolution
		// or package-expression syntax to remove an existing package.
		options = append(options, "--no-remove")
		env = noninteractiveEnvironment(os.Environ())
	}
	argv := append(append(options, "--"), missing...)
	return executeCommand(ctx, argv, env)
}

// Older APT versions can treat an unknown dotted name as a regular expression.
// Require every operand to exist literally in local repository metadata first.
// This does not refresh indexes or resolve virtual package/provider aliases.
func validateAPTNames(ctx context.Context, names []string) error {
	cache, err := exec.LookPath("apt-cache")
	if err != nil {
		return fmt.Errorf("exact APT name validation requires apt-cache: %w", err)
	}
	for _, name := range names {
		result, err := executeCommand(ctx, []string{cache, "show", "--", name}, nil)
		if err != nil {
			return fmt.Errorf("validate APT package %q: %w", name, err)
		}
		found := false
		for _, line := range strings.Split(result.Stdout, "\n") {
			if line == "Package: "+name {
				found = true
				break
			}
		}
		if result.ExitCode != 0 || !found {
			return fmt.Errorf("APT package %q has no exact match in local repository metadata; refresh guest package indexes or check the name", name)
		}
	}
	return nil
}

func resolvePackages(manager string, packages []execution.Package) ([]string, error) {
	var names []string
	seen := make(map[string]bool)
	for _, pkg := range packages {
		if pkg.Manager != "" && pkg.Manager != manager {
			return nil, fmt.Errorf("package %s:%s requires %s, but this guest uses %s", pkg.Manager, pkg.Name, pkg.Manager, manager)
		}
		native := []string{pkg.Name}
		if pkg.Manager == "" {
			native = canonicalPackages[pkg.Name][manager]
			if len(native) == 0 {
				return nil, fmt.Errorf("unknown canonical package %q: use apt:<exact-name> or dnf:<exact-name> for a native package", pkg.Name)
			}
		}
		for _, name := range native {
			if !seen[name] {
				names = append(names, name)
				seen[name] = true
			}
		}
	}
	return names, nil
}

func packageInstalled(ctx context.Context, manager, query, name string) (bool, error) {
	argv := []string{query, "-W", "-f=${db:Status-Status}", "--", name}
	if manager == "dnf" {
		argv = []string{query, "-q", "--quiet", "--", name}
	}
	result, err := executeCommand(ctx, argv, nil)
	if err != nil {
		return false, fmt.Errorf("query package %q: %w", name, err)
	}
	switch result.ExitCode {
	case 1:
		return false, nil
	case 0:
		if manager == "dnf" {
			return true, nil
		}
		switch strings.TrimSpace(result.Stdout) {
		case "installed":
			return true, nil
		case "not-installed", "config-files", "half-installed", "unpacked", "half-configured", "triggers-awaited", "triggers-pending":
			return false, nil
		default:
			return false, fmt.Errorf("query package %q returned unexpected dpkg status %q", name, result.Stdout)
		}
	default:
		return false, fmt.Errorf("query package %q failed with exit code %d: %s", name, result.ExitCode, result.Stderr)
	}
}

func noninteractiveEnvironment(environ []string) []string {
	env := make([]string, 0, len(environ)+1)
	for _, entry := range environ {
		if !strings.HasPrefix(entry, "DEBIAN_FRONTEND=") {
			env = append(env, entry)
		}
	}
	return append(env, "DEBIAN_FRONTEND=noninteractive")
}

func detectPackageManager() (string, error) {
	file, err := os.Open("/etc/os-release")
	if err != nil {
		return "", fmt.Errorf("detect guest OS: %w", err)
	}
	defer file.Close()
	values, err := parseOSRelease(file)
	if err != nil {
		return "", fmt.Errorf("parse /etc/os-release: %w", err)
	}
	return packageManagerForOS(values["ID"], values["ID_LIKE"])
}

func packageManagerForOS(id, idLike string) (string, error) {
	lookup := func(id string) string {
		switch id {
		case "debian", "ubuntu":
			return "apt"
		case "fedora", "rhel", "centos", "rocky", "almalinux":
			return "dnf"
		}
		return ""
	}
	if manager := lookup(id); manager != "" {
		return manager, nil
	}
	// Alpine is explicitly unsupported even if it advertises another family.
	if id != "alpine" {
		for _, family := range strings.Fields(idLike) {
			if manager := lookup(family); manager != "" {
				return manager, nil
			}
		}
	}
	return "", fmt.Errorf("unsupported guest OS %q (ID_LIKE=%q): package installation requires apt or dnf", id, idLike)
}

// Parse os-release assignments as data, never as shell commands. Expansion and
// concatenation are deliberately not performed.
func parseOSRelease(reader io.Reader) (map[string]string, error) {
	values := make(map[string]string)
	scanner := bufio.NewScanner(reader)
	for line := 1; scanner.Scan(); line++ {
		text := strings.TrimSpace(scanner.Text())
		if text == "" || strings.HasPrefix(text, "#") {
			continue
		}
		key, value, ok := strings.Cut(text, "=")
		if !ok || key == "" {
			return nil, fmt.Errorf("line %d: expected assignment", line)
		}
		parsed, err := parseOSReleaseValue(strings.TrimSpace(value))
		if err != nil {
			return nil, fmt.Errorf("line %d: %w", line, err)
		}
		values[strings.TrimSpace(key)] = parsed
	}
	return values, scanner.Err()
}

func parseOSReleaseValue(value string) (string, error) {
	if value == "" {
		return "", nil
	}
	var quote byte
	if value[0] == '\'' || value[0] == '"' {
		quote = value[0]
		if len(value) < 2 || value[len(value)-1] != quote {
			return "", fmt.Errorf("unterminated quoted value")
		}
		value = value[1 : len(value)-1]
	}
	var result strings.Builder
	for i := 0; i < len(value); i++ {
		c := value[i]
		if c == '\\' && quote != '\'' {
			if i+1 == len(value) {
				return "", fmt.Errorf("trailing escape in value")
			}
			next := value[i+1]
			if quote == 0 || strings.ContainsRune("$`\"\\", rune(next)) {
				result.WriteByte(next)
				i++
				continue
			}
		}
		if c == quote || quote == 0 && strings.ContainsRune(" \t\"'", rune(c)) {
			return "", fmt.Errorf("unexpected quote or whitespace in value")
		}
		result.WriteByte(c)
	}
	return result.String(), nil
}
