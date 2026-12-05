package repl

import (
	"fmt"
	"strings"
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
