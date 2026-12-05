package cli

import (
	"svm/internal/backend"

	"github.com/urfave/cli/v3"
)

func New(version VersionInfo, vmBackend backend.Backend) *cli.Command {
	return &cli.Command{
		Name:    "svm",
		Usage:   "Frontend for managing VMs",
		Version: version.String(),
		Commands: []*cli.Command{
			versionCommand(version),
			doctorCommand(vmBackend),
			listCommand(vmBackend),
			featuresCommand(vmBackend),
			featurePickerCommand(vmBackend),
			shellCommand(vmBackend),
			mountCommand(vmBackend),
			replCommand(vmBackend),
			machineStateCommand(vmBackend, "up", "start", "running"),
			machineStateCommand(vmBackend, "down", "stop", "stopped"),
		},
	}
}
