package server

import (
	"context"
	"fmt"
	"os"

	"svm/pkg/execution"
)

func updatePackages(ctx context.Context) (execution.Result, error) {
	manager, err := detectPackageManager()
	if err != nil {
		return execution.Result{}, err
	}
	if os.Geteuid() != 0 {
		return execution.Result{}, fmt.Errorf("refreshing package indexes requires root (effective UID 0); implicit sudo is not supported")
	}
	switch manager {
	case "apt":
		return executeCommand(ctx, []string{"apt-get", "update"}, noninteractiveEnvironment(os.Environ()))
	case "dnf":
		return executeCommand(ctx, []string{"dnf", "makecache", "--refresh", "-y"}, nil)
	case "apk":
		return executeCommand(ctx, []string{"apk", "update"}, nil)
	default:
		return execution.Result{}, fmt.Errorf("unsupported package manager %q", manager)
	}
}
