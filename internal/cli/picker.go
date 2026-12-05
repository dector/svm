package cli

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"sort"
	"strings"
	"unicode"
	"unicode/utf8"

	"svm/internal/backend"

	"github.com/urfave/cli/v3"
	"golang.org/x/sys/unix"
	"golang.org/x/term"
)

func selectMachine(ctx context.Context, cmd *cli.Command, machines []backend.VM) (name string, err error) {
	usage := fmt.Sprintf("svm %s <name>", cmd.Name)
	title := "Start a VM"
	if cmd.Name == "down" {
		title = "Stop a VM"
	} else if cmd.Name == "shell" {
		title = "Open a shell"
	} else if cmd.Name == "repl" {
		title = "Open a REPL"
	} else if cmd.Name == "features" || cmd.Name == "ff" {
		title = "View enabled features"
	} else if cmd.Name == "mount" {
		title = "Mount a directory"
		usage = mountUsage
	}
	canceled := func(cause error) error {
		return &commandError{message: "VM selection canceled.", cause: cause}
	}
	inputEnded := func() error {
		return &commandError{
			message: "Input ended before a VM was selected.",
			hint:    fmt.Sprintf("Select a VM interactively, or provide its name with `%s`.", usage),
			cause:   io.EOF,
		}
	}
	if ctx.Err() != nil {
		return "", canceled(ctx.Err())
	}
	if len(machines) == 0 {
		return "", &commandError{
			message: "No VMs available.",
			hint:    "Create one with `svm up --new <name> <image>`.",
		}
	}
	input, inputOK := cmd.Reader.(*os.File)
	output, outputOK := cmd.ErrWriter.(*os.File)
	if !inputOK || !outputOK || !term.IsTerminal(int(input.Fd())) || !term.IsTerminal(int(output.Fd())) {
		return "", &commandError{
			message: "A VM name is required when input or output is not interactive.",
			usage:   usage,
			hint:    "Run `svm ls` to see available VMs.",
		}
	}

	// Sort a copy: the caller's list and original names remain unchanged.
	machines = append([]backend.VM(nil), machines...)
	sort.SliceStable(machines, func(i, j int) bool {
		if (machines[i].State == "running") != (machines[j].State == "running") {
			return machines[i].State == "running"
		}
		return machines[i].Name < machines[j].Name
	})
	state, err := term.MakeRaw(int(input.Fd()))
	if err != nil {
		return "", &commandError{message: "Could not open the VM picker.", cause: err, detail: err.Error()}
	}
	display := inlinePicker{output: output}
	defer func() {
		// Clear only our rows, then attempt every remaining cleanup.
		clearErr := display.draw(nil)
		_, cursorErr := io.WriteString(output, "\x1b[?25h")
		restoreErr := term.Restore(int(input.Fd()), state)
		if err == nil {
			err = errors.Join(clearErr, cursorErr, restoreErr)
		}
	}()
	if _, err := io.WriteString(output, "\x1b[?25l"); err != nil {
		return "", err
	}

	color := useColor(output)
	style := func(code, text string) string {
		if color {
			return "\x1b[" + code + "m" + text + "\x1b[0m"
		}
		return text
	}
	query := ""
	searching := false
	selected, start := 0, 0
	filtered := machines
	filter := func() {
		filtered = nil
		for _, m := range machines {
			if strings.Contains(strings.ToLower(m.Name), strings.ToLower(query)) {
				filtered = append(filtered, m)
			}
		}
		selected, start = 0, 0
	}
	for {
		if ctx.Err() != nil {
			return "", canceled(ctx.Err())
		}
		width, height, sizeErr := term.GetSize(int(output.Fd()))
		if sizeErr != nil {
			return "", sizeErr
		}
		// Leave a blank cursor row below the picker; avoid terminal auto-wrap.
		width, height = max(1, width-1), max(1, height)
		showSearch := searching || query != ""
		reserved := 6
		if showSearch {
			reserved++
		}
		rows := min(8, max(0, height-reserved))
		if selected < start {
			start = selected
		}
		if selected >= start+rows {
			start = max(0, selected-rows+1)
		}
		count := fmt.Sprintf("%d available", len(machines))
		if query != "" {
			count = fmt.Sprintf("%d of %d matching", len(filtered), len(machines))
		}
		heading := pickerText("  "+title+"  ·  "+count, width)
		heading = strings.Replace(heading, title, style("1", title), 1)
		heading = strings.Replace(heading, count, style("2;90", count), 1)
		lines := []string{heading, ""}
		if len(filtered) == 0 && rows > 0 {
			lines = append(lines, pickerText("  No matching VMs.", width))
		} else {
			for i := start; i < len(filtered) && i < start+rows; i++ {
				m := filtered[i]
				marker := " "
				if i == selected {
					marker = "❯"
				}
				symbol, code := "○", "90"
				if m.State == "running" {
					symbol, code = "●", "32"
				}
				// Clip before adding trusted ANSI sequences. Non-ASCII glyphs
				// count as two columns conservatively, avoiding terminal wrapping.
				prefix := "  " + marker + " " + symbol + " "
				line := pickerText(prefix+m.Name, width)
				if strings.HasPrefix(line, prefix) {
					name := strings.TrimPrefix(line, prefix)
					if i == selected {
						name = style("1", name)
					}
					line = "  " + style("36", marker) + " " + style(code, symbol) + " " + name
				}
				lines = append(lines, line)
			}
		}
		lines = append(lines, "")
		if showSearch {
			label := "  Filter: "
			if searching {
				label = "  / "
			}
			lines = append(lines, pickerText(label+query, width))
		}
		controls := "  j/k move · J/K jump 5 · / search"
		actions := "  enter select · esc/ctrl+c cancel"
		if searching {
			controls = "  Type to filter · backspace erase"
			actions = "  enter navigate · esc clear · ctrl+c cancel"
		}
		lines = append(lines, style("2;90", pickerText(controls, width)), style("2;90", pickerText(actions, width)))
		if len(lines) >= height {
			lines = lines[:max(0, height-1)]
		}
		if err := display.draw(lines); err != nil {
			return "", err
		}
		r, readErr := pickerReadRune(ctx, input)
		if readErr != nil {
			if ctx.Err() != nil {
				return "", canceled(ctx.Err())
			}
			if errors.Is(readErr, io.EOF) {
				return "", inputEnded()
			}
			return "", readErr
		}
		switch r {
		case 3:
			return "", canceled(nil)
		case 4:
			return "", inputEnded()
		case 27:
			if !searching {
				return "", canceled(nil)
			}
			query, searching = "", false
			filter()
		case '\r', '\n':
			if searching {
				searching = false
			} else if len(filtered) > 0 {
				return filtered[selected].Name, nil
			}
		default:
			if searching {
				if r == 127 || r == '\b' {
					_, size := utf8.DecodeLastRuneInString(query)
					query = query[:len(query)-size]
				} else if unicode.IsPrint(r) {
					query += string(r)
				}
				filter()
				continue
			}
			step := 0
			switch r {
			case '/':
				searching = true
			case 'j':
				step = 1
			case 'k':
				step = -1
			case 'J':
				step = 5
			case 'K':
				step = -5
			}
			if len(filtered) > 0 {
				selected += step
				if selected >= len(filtered) {
					selected = 0
				} else if selected < 0 {
					selected = len(filtered) - 1
				}
			}
		}
	}
}

// inlinePicker keeps the cursor on a blank row below its output. Redraws and
// cleanup touch only the rows it printed, never the surrounding terminal output.
type inlinePicker struct {
	output io.Writer
	rows   int
}

func (p *inlinePicker) draw(lines []string) error {
	var frame strings.Builder
	frame.WriteByte('\r')
	if p.rows > 0 {
		fmt.Fprintf(&frame, "\x1b[%dA", p.rows)
	}
	rows := max(p.rows, len(lines))
	for i := 0; i < rows; i++ {
		frame.WriteString("\x1b[2K")
		if i < len(lines) {
			frame.WriteString(lines[i])
		}
		frame.WriteString("\r\n")
	}
	if extra := rows - len(lines); extra > 0 {
		fmt.Fprintf(&frame, "\x1b[%dA", extra)
	}
	if _, err := io.WriteString(p.output, frame.String()); err != nil {
		return err
	}
	p.rows = len(lines)
	return nil
}

// pickerText removes terminal controls, including bidi formatting, and clips
// conservatively without splitting UTF-8. Never render untrusted names directly.
func pickerText(text string, columns int) string {
	var out strings.Builder
	for _, r := range text {
		if unicode.IsControl(r) || unicode.Is(unicode.Cf, r) || r == '\u2028' || r == '\u2029' {
			r = '\ufffd'
		}
		width := 1
		if r > unicode.MaxASCII {
			width = 2
		}
		if columns < width {
			break
		}
		out.WriteRune(r)
		columns -= width
	}
	return out.String()
}

// Poll rather than leaving a blocked reader goroutine behind on cancellation.
// A short timeout also checks context while waiting for an incomplete UTF-8 rune.
func pickerReadRune(ctx context.Context, input *os.File) (rune, error) {
	var encoded [utf8.UTFMax]byte
	for n := 0; n < len(encoded); {
		if err := ctx.Err(); err != nil {
			return 0, err
		}
		fds := []unix.PollFd{{Fd: int32(input.Fd()), Events: unix.POLLIN}}
		ready, err := unix.Poll(fds, 100)
		if errors.Is(err, unix.EINTR) {
			continue
		}
		if err != nil {
			return 0, err
		}
		if ready == 0 {
			continue
		}
		if fds[0].Revents&unix.POLLNVAL != 0 {
			return 0, os.ErrClosed
		}
		if err := ctx.Err(); err != nil {
			return 0, err
		}
		count, err := input.Read(encoded[n : n+1])
		if err != nil {
			return 0, err
		}
		if count == 0 {
			return 0, io.EOF
		}
		n += count
		if utf8.FullRune(encoded[:n]) {
			r, _ := utf8.DecodeRune(encoded[:n])
			return r, nil
		}
	}
	return utf8.RuneError, nil
}
