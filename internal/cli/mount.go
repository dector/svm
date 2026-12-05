package cli

import (
	"context"
	"fmt"
	"os"
	"path"
	"path/filepath"
	"strings"

	"svm/internal/backend"

	"github.com/urfave/cli/v3"
)

const mountUsage = "svm mount [name] <host-path> <vm-path> [--ro] [-p | --persist]\n       svm mount [name] <host-path>:<vm-path>[:options]"

func mountCommand(vmBackend backend.Backend) *cli.Command {
	return &cli.Command{
		Name:        "mount",
		Usage:       "Mount a host directory into a VM (temporary and read-write by default)",
		Description: "Compact options: ro or rw, and persist, separated by commas.",
		ArgsUsage:   "[name] <host-path> <vm-path> | [name] <host-path>:<vm-path>[:options]",
		Flags: []cli.Flag{
			&cli.BoolFlag{Name: "persist", Aliases: []string{"p"}, Usage: "Save the mount on a stopped or created VM"},
			&cli.BoolFlag{Name: "ro", Usage: "Mount read-only"},
		},
		Action: func(ctx context.Context, cmd *cli.Command) error {
			name, mount, err := parseMount(cmd.Args().Slice(), cmd.Bool("ro"), cmd.Bool("persist"))
			if err != nil {
				return err
			}
			mounter, ok := vmBackend.(backend.Mounter)
			if !ok {
				return &commandError{message: "The VM backend does not support mounts."}
			}
			machines, err := vmBackend.List(ctx)
			if err != nil {
				return backendError("Could not list VMs.", err)
			}
			if name == "" {
				name, err = selectMachine(ctx, cmd, machines)
				if err != nil {
					return err
				}
			}
			var target *backend.VM
			for i := range machines {
				if machines[i].Name == name {
					target = &machines[i]
					break
				}
			}
			if target == nil {
				return &commandError{message: fmt.Sprintf("VM %q not found.", name), hint: "Run `svm ls` to see available VMs."}
			}
			if mount.Persistent {
				if target.State != "stopped" && target.State != "created" {
					return &commandError{
						message: fmt.Sprintf("Persistent mounts require a stopped or created VM; VM %q is %s.", name, target.State),
						hint:    fmt.Sprintf("Stop it yourself with `svm down %q`, or omit --persist for a temporary mount on a running VM.", name),
					}
				}
			} else if target.State != "running" {
				return &commandError{
					message: fmt.Sprintf("Temporary mounts require a running VM; VM %q is %s.", name, target.State),
					hint:    fmt.Sprintf("Start it with `svm up %q`, or use --persist on a stopped or created VM.", name),
				}
			}
			if err := mounter.Mount(ctx, name, mount, commandStreams(cmd)); err != nil {
				return backendError(fmt.Sprintf("Could not mount directory in VM %q.", name), err)
			}
			return nil
		},
	}
}

func parseMount(args []string, readOnly, persistent bool) (string, backend.MountOptions, error) {
	mount := backend.MountOptions{ReadOnly: readOnly, Persistent: persistent}
	invalid := func(message string) (string, backend.MountOptions, error) {
		return "", mount, &commandError{message: message, usage: mountUsage}
	}
	if len(args) == 0 {
		return invalid("Expected a host directory and an absolute VM path.")
	}
	name := ""
	if first := args[0]; !strings.HasPrefix(first, "/") && !strings.HasPrefix(first, "~") && !strings.HasPrefix(first, "./") {
		name, args = first, args[1:]
		if strings.TrimSpace(name) == "" {
			return invalid("VM name must not be empty.")
		}
	}
	switch len(args) {
	case 1:
		parts := strings.Split(args[0], ":")
		if len(parts) < 2 || len(parts) > 3 {
			return invalid("Expected host-path:vm-path[:options].")
		}
		mount.HostPath, mount.GuestPath = parts[0], parts[1]
		if len(parts) == 3 {
			access := ""
			for _, option := range strings.Split(parts[2], ",") {
				switch option {
				case "ro", "rw":
					if access != "" && access != option {
						return invalid("Mount options ro and rw conflict.")
					}
					access = option
				case "persist":
					mount.Persistent = true
				default:
					return invalid(fmt.Sprintf("Unknown mount option %q; use ro, rw, or persist.", option))
				}
			}
			if access == "rw" && readOnly {
				return invalid("Mount option rw conflicts with --ro.")
			}
			mount.ReadOnly = readOnly || access == "ro"
		}
	case 2:
		mount.HostPath, mount.GuestPath = args[0], args[1]
	default:
		return invalid("Expected a host directory and a VM path, either separate or joined with ':'.")
	}
	if mount.HostPath == "" || invalidMountPath(mount.HostPath) {
		return invalid("Host path must be nonempty and contain no colons or NUL characters.")
	}
	if strings.HasPrefix(mount.HostPath, "~") {
		if mount.HostPath != "~" && !strings.HasPrefix(mount.HostPath, "~/") {
			return invalid("Use ~/ for paths relative to your home directory; ~user paths are not supported.")
		}
		home, err := os.UserHomeDir()
		if err != nil {
			return invalid(fmt.Sprintf("Could not resolve your home directory: %v", err))
		}
		mount.HostPath = filepath.Join(home, strings.TrimPrefix(mount.HostPath, "~"))
	}
	host, err := filepath.Abs(mount.HostPath)
	if err != nil {
		return invalid(fmt.Sprintf("Could not resolve host path: %v", err))
	}
	mount.HostPath = host
	if invalidMountPath(host) {
		return invalid("Resolved host path contains unsupported characters.")
	}
	info, err := os.Stat(host)
	if err != nil {
		return invalid(fmt.Sprintf("Could not access host directory %q: %v", host, err))
	}
	if !info.IsDir() {
		return invalid(fmt.Sprintf("Host path %q is not a directory.", host))
	}
	if !path.IsAbs(mount.GuestPath) || invalidMountPath(mount.GuestPath) {
		return invalid("VM path must be absolute and contain no colons or NUL characters.")
	}
	mount.GuestPath = path.Clean(mount.GuestPath)
	return name, mount, nil
}

func invalidMountPath(value string) bool {
	return strings.ContainsAny(value, ":\x00")
}
