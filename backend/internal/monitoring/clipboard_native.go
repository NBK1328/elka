package monitoring

import (
	"errors"
	"os"
	"os/exec"
	"runtime"
	"strings"
)

// nativeClipboardWrite is a variable so tests can stub the OS clipboard.
var nativeClipboardWrite = writeNativeClipboard

func clipboardUTF8Env() []string {
	env := os.Environ()
	out := make([]string, 0, len(env)+2)
	for _, entry := range env {
		key, _, _ := strings.Cut(entry, "=")
		switch key {
		case "LANG", "LC_ALL", "LC_CTYPE":
			continue
		}
		out = append(out, entry)
	}
	return append(out, "LANG=en_US.UTF-8", "LC_ALL=en_US.UTF-8")
}

func writeNativeClipboard(text string) error {
	switch runtime.GOOS {
	case "darwin":
		cmd := exec.Command("pbcopy")
		cmd.Stdin = strings.NewReader(text)
		// A Finder-launched app can inherit a minimal environment. Without a UTF-8 locale
		// pbcopy interprets stdin using a legacy Mac encoding and produces mojibake for
		// Cyrillic headers and units.
		cmd.Env = clipboardUTF8Env()
		return cmd.Run()
	case "windows":
		cmd := exec.Command("powershell", "-NoProfile", "-STA", "-Command", "[Console]::InputEncoding=[Text.Encoding]::UTF8; Set-Clipboard -Value ([Console]::In.ReadToEnd())")
		cmd.Stdin = strings.NewReader(text)
		return cmd.Run()
	default:
		candidates := [][]string{
			{"wl-copy"},
			{"xclip", "-selection", "clipboard"},
			{"xsel", "--clipboard", "--input"},
		}
		var lastErr error
		for _, candidate := range candidates {
			cmd := exec.Command(candidate[0], candidate[1:]...)
			cmd.Stdin = strings.NewReader(text)
			cmd.Env = clipboardUTF8Env()
			if err := cmd.Run(); err == nil {
				return nil
			} else {
				lastErr = err
			}
		}
		if lastErr == nil {
			lastErr = errors.New("no clipboard tool found (install wl-clipboard, xclip or xsel)")
		}
		return lastErr
	}
}
