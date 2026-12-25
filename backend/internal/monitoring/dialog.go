package monitoring

import (
	"fmt"
	"os/exec"
	"runtime"
	"strings"
	"time"
)

// chooseSnapshotDirectory always asks the user for a destination folder through the platform's
// native dialog. There is no default folder: an empty string means the user cancelled the dialog.
func chooseSnapshotDirectory() (string, error) {
	switch runtime.GOOS {
	case "darwin":
		output, err := exec.Command("osascript", "-e", `POSIX path of (choose folder with prompt "Куда сохранить снапшот мониторинга?")`).CombinedOutput()
		if err != nil {
			text := string(output)
			if strings.Contains(text, "-128") || strings.Contains(text, "User canceled") || strings.TrimSpace(text) == "" {
				return "", nil
			}
			return "", fmt.Errorf("choose folder: %w (%s)", err, strings.TrimSpace(text))
		}
		return strings.TrimSpace(string(output)), nil
	case "windows":
		script := `Add-Type -AssemblyName System.Windows.Forms
$dialog = New-Object System.Windows.Forms.FolderBrowserDialog
$dialog.Description = 'Куда сохранить снапшот мониторинга?'
$dialog.ShowNewFolderButton = $true
if ($dialog.ShowDialog() -eq [System.Windows.Forms.DialogResult]::OK) { Write-Output $dialog.SelectedPath }`
		output, err := exec.Command("powershell", "-NoProfile", "-STA", "-WindowStyle", "Hidden", "-Command", script).CombinedOutput()
		if err != nil {
			if strings.TrimSpace(string(output)) == "" {
				return "", nil
			}
			return "", fmt.Errorf("choose folder: %w (%s)", err, strings.TrimSpace(string(output)))
		}
		return strings.TrimSpace(string(output)), nil
	default:
		output, err := exec.Command("zenity", "--file-selection", "--directory", "--title=Куда сохранить снапшот мониторинга?").CombinedOutput()
		if err == nil {
			return strings.TrimSpace(string(output)), nil
		}
		if _, notFound := err.(*exec.ExitError); !notFound {
			// zenity is not installed; try the KDE dialog before reporting an error.
		} else if strings.TrimSpace(string(output)) == "" {
			return "", nil
		}
		output, kdeErr := exec.Command("kdialog", "--getexistingdirectory", "--title", "Куда сохранить снапшот мониторинга?").CombinedOutput()
		if kdeErr == nil {
			return strings.TrimSpace(string(output)), nil
		}
		return "", fmt.Errorf("choose folder: установите zenity или kdialog")
	}
}

// defaultLogExportName builds a safe filename for the native save dialog.
func defaultLogExportName(unit string) string {
	base := sanitizeFilename(unit)
	if base == "" {
		base = "service"
	}
	return fmt.Sprintf("%s-%s.log", base, time.Now().Format("20060102-150405"))
}

func appleScriptQuoted(value string) string {
	value = strings.ReplaceAll(value, `\`, `\\`)
	value = strings.ReplaceAll(value, `"`, `\"`)
	return `"` + value + `"`
}

// chooseLogExportPath asks the user where to save the service log. It returns an empty string
// when the dialog is cancelled and never displays the log in a preview first.
func chooseLogExportPath(defaultName string) (string, error) {
	defaultName = strings.TrimSpace(defaultName)
	if defaultName == "" {
		defaultName = defaultLogExportName("service")
	}
	switch runtime.GOOS {
	case "darwin":
		script := fmt.Sprintf(`POSIX path of (choose file name with prompt "Куда сохранить лог сервиса?" default name %s)`, appleScriptQuoted(defaultName))
		output, err := exec.Command("osascript", "-e", script).CombinedOutput()
		if err != nil {
			text := string(output)
			if strings.Contains(text, "-128") || strings.Contains(text, "User canceled") || strings.TrimSpace(text) == "" {
				return "", nil
			}
			return "", fmt.Errorf("choose file name: %w (%s)", err, strings.TrimSpace(text))
		}
		return strings.TrimSpace(string(output)), nil
	case "windows":
		escapedName := strings.ReplaceAll(defaultName, "'", "''")
		script := fmt.Sprintf(`Add-Type -AssemblyName System.Windows.Forms
$dialog = New-Object System.Windows.Forms.SaveFileDialog
$dialog.Title = 'Куда сохранить лог сервиса?'
$dialog.Filter = 'Лог-файлы (*.log)|*.log|Все файлы (*.*)|*.*'
$dialog.FileName = '%s'
if ($dialog.ShowDialog() -eq [System.Windows.Forms.DialogResult]::OK) { Write-Output $dialog.FileName }`, escapedName)
		output, err := exec.Command("powershell", "-NoProfile", "-STA", "-WindowStyle", "Hidden", "-Command", script).CombinedOutput()
		if err != nil {
			if strings.TrimSpace(string(output)) == "" {
				return "", nil
			}
			return "", fmt.Errorf("choose file name: %w (%s)", err, strings.TrimSpace(string(output)))
		}
		return strings.TrimSpace(string(output)), nil
	default:
		output, err := exec.Command("zenity", "--file-selection", "--save", "--confirm-overwrite", "--title=Куда сохранить лог сервиса?", "--filename="+defaultName).CombinedOutput()
		if err == nil {
			return strings.TrimSpace(string(output)), nil
		}
		if _, isExit := err.(*exec.ExitError); isExit && strings.TrimSpace(string(output)) == "" {
			return "", nil
		}
		output, kdeErr := exec.Command("kdialog", "--getsavefilename", defaultName, "*.log").CombinedOutput()
		if kdeErr == nil {
			return strings.TrimSpace(string(output)), nil
		}
		if _, isExit := kdeErr.(*exec.ExitError); isExit && strings.TrimSpace(string(output)) == "" {
			return "", nil
		}
		return "", fmt.Errorf("choose file name: установите zenity или kdialog")
	}
}
