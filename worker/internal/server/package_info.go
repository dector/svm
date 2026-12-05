package server

import (
	"context"
	"fmt"
	"os/exec"
	"strings"
	"text/tabwriter"

	"svm/pkg/execution"
)

func infoPackages(ctx context.Context, packages []execution.Package) (execution.Result, error) {
	manager, err := detectPackageManager()
	if err != nil {
		return execution.Result{}, err
	}
	// Reject invalid or mismatched operands before querying anything.
	names, err := resolvePackages(manager, packages)
	if err != nil {
		return execution.Result{}, err
	}
	queryName := "dpkg-query"
	switch manager {
	case "dnf":
		queryName = "rpm"
	case "apk":
		queryName = "apk"
	}
	query, err := exec.LookPath(queryName)
	if err != nil {
		return execution.Result{}, fmt.Errorf("package query tool %s unavailable: %w", queryName, err)
	}
	statuses := make(map[string]string, len(names))
	for _, name := range names {
		installed, err := packageInstalled(ctx, manager, query, name)
		if err != nil {
			return execution.Result{}, err
		}
		status := "not installed"
		if installed {
			status = "installed"
		}
		statuses[name] = status
	}
	var output strings.Builder
	writer := tabwriter.NewWriter(&output, 0, 4, 2, ' ', 0)
	fmt.Fprintln(writer, "PACKAGE\tMANAGER\tNATIVE\tSTATUS")
	for _, pkg := range packages {
		native, err := resolvePackages(manager, []execution.Package{pkg})
		if err != nil {
			return execution.Result{}, err
		}
		label := pkg.Name
		if pkg.Manager != "" {
			label = pkg.Manager + ":" + pkg.Name
		}
		for _, name := range native {
			fmt.Fprintf(writer, "%s\t%s\t%s\t%s\n", label, manager, name, statuses[name])
		}
	}
	writer.Flush()
	return execution.Result{Stdout: output.String()}, nil
}
