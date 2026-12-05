package repl

import (
	"fmt"
	"strings"

	"svm/pkg/execution"
)

// parse splits a single line without performing shell expansion or substitution.
func parse(line string) ([]string, error) {
	var args []string
	var word strings.Builder
	var quote byte
	started := false
	for i := 0; i < len(line); i++ {
		c := line[i]
		if quote == '\'' {
			if c == '\'' {
				quote = 0
			} else {
				word.WriteByte(c)
			}
			continue
		}
		if quote == '"' {
			switch c {
			case '"':
				quote = 0
			case '\\':
				if i+1 == len(line) {
					return nil, fmt.Errorf("unfinished escape in double quotes")
				}
				next := line[i+1]
				if next == '$' || next == '`' || next == '"' || next == '\\' {
					i++
					word.WriteByte(next)
				} else {
					word.WriteByte(c)
				}
			default:
				word.WriteByte(c)
			}
			continue
		}
		switch c {
		case ' ', '\t', '\r', '\n':
			if started {
				args = append(args, word.String())
				word.Reset()
				started = false
			}
		case '\'', '"':
			started = true
			quote = c
		case '\\':
			if i+1 == len(line) {
				return nil, fmt.Errorf("unfinished escape: a backslash must be followed by a character")
			}
			i++
			started = true
			word.WriteByte(line[i])
		case '|', '&', ';', '<', '>', '`':
			if c == '>' && len(args) >= 2 && args[0] == "pkg" && (args[1] == "i" || args[1] == "install") && managerMarkerPrefix(word.String()) && (i+1 == len(line) || strings.ContainsRune(" \t\r\n", rune(line[i+1]))) {
				word.WriteByte(c)
				continue
			}
			return nil, fmt.Errorf("shell operator %q is not supported; quote or escape it to pass it literally", c)
		default:
			started = true
			word.WriteByte(c)
		}
	}
	if quote != 0 {
		return nil, fmt.Errorf("unmatched %c quote; quotes must close on the same line", quote)
	}
	if started {
		args = append(args, word.String())
	}
	return args, nil
}

// managerMarkerPrefix recognizes only manager identifiers followed by a dash,
// not arbitrary words containing shell redirection syntax.
func managerMarkerPrefix(word string) bool {
	if len(word) < 2 || word[len(word)-1] != '-' {
		return false
	}
	for i, c := range word[:len(word)-1] {
		if c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || i > 0 && (c >= '0' && c <= '9' || c == '_' || c == '-') {
			continue
		}
		return false
	}
	return true
}

func parsePackage(args []string) (execution.Request, error) {
	if len(args) == 2 && args[1] == "list" {
		return execution.Request{List: &execution.ListRequest{}}, nil
	}
	if len(args) == 2 && (args[1] == "up" || args[1] == "update") {
		return execution.Request{Update: &execution.UpdateRequest{}}, nil
	}
	if len(args) >= 2 && (args[1] == "i" || args[1] == "install" || args[1] == "info") {
		return parsePackageOperands(args)
	}
	return execution.Request{}, fmt.Errorf("Usage: pkg install|i <packages...> | pkg list | pkg up|update | pkg info <packages...>")
}

// parsePackageOperands shares native prefixes and persistent markers across
// installation and read-only information requests.
func parsePackageOperands(args []string) (execution.Request, error) {
	if len(args) < 3 {
		return execution.Request{}, fmt.Errorf("Usage: pkg %s <package|manager:package|manager-> ...>", args[1])
	}
	request := execution.Request{Install: &execution.InstallRequest{}}
	manager := ""
	pendingMarker := false
	for _, arg := range args[2:] {
		if strings.HasSuffix(arg, "->") {
			manager = strings.TrimSuffix(arg, "->")
			if manager != "apt" && manager != "dnf" && manager != "apk" {
				return execution.Request{}, fmt.Errorf("unsupported package manager %q (use apt, dnf, or apk)", manager)
			}
			pendingMarker = true
			continue
		}
		pkg := execution.Package{Name: arg, Manager: manager}
		if prefix, name, ok := strings.Cut(arg, ":"); ok {
			if prefix == "" {
				return execution.Request{}, fmt.Errorf("package manager prefix must not be empty")
			}
			pkg.Manager, pkg.Name = prefix, name
		}
		request.Install.Packages = append(request.Install.Packages, pkg)
		pendingMarker = false
	}
	if pendingMarker {
		return execution.Request{}, fmt.Errorf("package manager marker %q requires a following package", manager+"->")
	}
	if args[1] == "info" {
		request.Info = &execution.InfoRequest{Packages: request.Install.Packages}
		request.Install = nil
	}
	if err := request.Validate(); err != nil {
		return execution.Request{}, err
	}
	return request, nil
}
