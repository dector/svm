// Package execution defines transport-independent guest operations.
// A REPL interprets input into requests; executors never parse REPL syntax.
package execution

import (
	"context"
	"fmt"
	"strings"
)

// Request contains exactly one operation. No operation interprets shell syntax.
type Request struct {
	Argv     []string         `json:"argv,omitempty"`
	Install  *InstallRequest  `json:"install,omitempty"`
	List     *ListRequest     `json:"list,omitempty"`
	Update   *UpdateRequest   `json:"update,omitempty"`
	Info     *InfoRequest     `json:"info,omitempty"`
	Features *FeaturesRequest `json:"features,omitempty"`
}

// FeaturesRequest lists or updates the worker's enabled feature records.
// Enable records a positive version; disable removes a record idempotently.
// These operations record state only and do not provision software.
type FeaturesRequest struct {
	Action  string `json:"action"`
	Name    string `json:"name,omitempty"`
	Version int    `json:"version,omitempty"`
}

// ListRequest lists canonical packages and their native mappings.
type ListRequest struct{}

// UpdateRequest refreshes repository metadata without upgrading packages.
type UpdateRequest struct{}

// InfoRequest resolves packages and reports their installed status.
type InfoRequest struct {
	Packages []Package `json:"packages"`
}

// InstallRequest ensures that every requested package is installed. Adapters
// validate the entire list before mutation; package manager failures can still
// leave partial changes. Canonical names are translated by guest adapters.
type InstallRequest struct {
	Packages []Package `json:"packages"`
}

// Package uses a canonical Name when Manager is empty. Otherwise Name is an
// exact native package name for that manager, never an expression or option.
// A manager-qualified name requires that manager on the target guest.
type Package struct {
	Name    string `json:"name"`
	Manager string `json:"manager,omitempty"`
}

// Validate checks request shape without inspecting the target OS.
func (r Request) Validate() error {
	operations := 0
	if len(r.Argv) != 0 {
		operations++
	}
	if r.Install != nil {
		operations++
	}
	if r.List != nil {
		operations++
	}
	if r.Update != nil {
		operations++
	}
	if r.Info != nil {
		operations++
	}
	if r.Features != nil {
		operations++
	}
	if operations != 1 {
		return fmt.Errorf("request must contain exactly one operation")
	}
	if r.Features != nil {
		f := r.Features
		switch f.Action {
		case "list":
			if f.Name != "" || f.Version != 0 {
				return fmt.Errorf("features list does not accept name or version")
			}
		case "enable":
			if strings.TrimSpace(f.Name) == "" || f.Version <= 0 {
				return fmt.Errorf("features enable requires a name and a positive version")
			}
		case "disable":
			if strings.TrimSpace(f.Name) == "" || f.Version != 0 {
				return fmt.Errorf("features disable requires a name and does not accept version")
			}
		default:
			return fmt.Errorf("unsupported features action %q (use list, enable, or disable)", f.Action)
		}
		return nil
	}
	if r.List != nil || r.Update != nil {
		return nil
	}
	var packages []Package
	if r.Install != nil {
		packages = r.Install.Packages
	}
	if r.Info != nil {
		packages = r.Info.Packages
	}
	if r.Install != nil || r.Info != nil {
		if len(packages) == 0 {
			return fmt.Errorf("package operation requires at least one package")
		}
		for _, p := range packages {
			if p.Manager != "" && p.Manager != "apt" && p.Manager != "dnf" && p.Manager != "apk" {
				return fmt.Errorf("unsupported package manager %q (use apt, dnf, or apk)", p.Manager)
			}
			if !validPackageName(p.Name) {
				return fmt.Errorf("invalid package name %q: use a name, not an option, pattern, or path", p.Name)
			}
			// APT recognizes suffix actions even after --. Reject expressions
			// rather than accidentally removing or changing the requested name.
			if p.Manager == "apt" && (p.Name[len(p.Name)-1] == '-' || p.Name[len(p.Name)-1] == '+') {
				return fmt.Errorf("APT exact names must not end in + or -: suffix expressions are unsupported")
			}
		}
		return nil
	}
	if len(r.Argv) == 0 || r.Argv[0] == "" {
		return fmt.Errorf("execution requires a nonempty executable")
	}
	return nil
}

func validPackageName(name string) bool {
	if name == "" {
		return false
	}
	for i := 0; i < len(name); i++ {
		c := name[i]
		alnum := c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9'
		if !alnum && (i == 0 || c != '+' && c != '-' && c != '.' && c != '_') {
			return false
		}
	}
	return true
}

// Result distinguishes an ordinary command failure from an execution error.
// Output is buffered; interactive and streaming commands are not supported yet.
type Result struct {
	Stdout   string    `json:"stdout"`
	Stderr   string    `json:"stderr"`
	ExitCode int       `json:"exit_code"`
	Features []Feature `json:"features,omitempty"`
}

// Feature is an enabled feature recorded by the worker.
type Feature struct {
	Name      string `json:"name"`
	Version   int    `json:"version"`
	EnabledAt string `json:"enabled_at"`
}

// Executor can be implemented by a worker client or a direct SSH interpreter.
type Executor interface {
	Execute(context.Context, Request) (Result, error)
}
