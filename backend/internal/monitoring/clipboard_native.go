package monitoring

import (
	"errors"
	"os/exec"
	"runtime"
	"strings"
)

// nativeClipboardWrite is a variable so tests can stub the OS clipboard.
var nativeClipboardWrite = writeNativeClipboard

func writeNativeClipboard(text string) error {
	switch runtime.GOOS {
	case "darwin":
		cmd := exec.Command("pbcopy")
		cmd.Stdin = strings.NewReader(text)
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
