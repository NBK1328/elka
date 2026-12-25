package monitoring

import (
	"fmt"
	"os/exec"
	"runtime"
	"strings"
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

// sanitizeExportName turns a service, container or host name into a short filename component.
// Only letters, digits, hyphen and underscore are kept; dots and other punctuation are replaced.
func sanitizeExportName(value string, limit int) string {
	value = strings.TrimSpace(value)
	var b strings.Builder
	lastUnderscore := false
	for _, r := range value {
		allowed := (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9') || r == '-' || r == '_'
		if allowed {
			if r == '_' {
				if lastUnderscore {
					continue
				}
				lastUnderscore = true
			} else {
				lastUnderscore = false
			}
			b.WriteRune(r)
			continue
		}
		if !lastUnderscore {
			b.WriteByte('_')
			lastUnderscore = true
		}
	}
	base := strings.Trim(b.String(), "_-")
	if limit > 0 && len([]rune(base)) > limit {
		base = strings.Trim(string([]rune(base)[:limit]), "_-")
	}
	return base
}

// defaultLogExportName builds a short filename for service log export: nginx.log.
func defaultLogExportName(unit string) string {
	base := sanitizeExportName(unit, 48)
	lower := strings.ToLower(base)
	if strings.HasSuffix(lower, "_service") || strings.HasSuffix(lower, "-service") {
		base = base[:len(base)-len("_service")]
	}
	if base == "" {
		base = "service"
	}
	return base + ".log"
}

// defaultContainerLogExportName uses the container name when it is short and clean, otherwise the
// short container ID. There is no timestamp or host suffix in the default file name.
func defaultContainerLogExportName(containerID, name string) string {
	base := sanitizeExportName(name, 40)
	if base != "" && len([]rune(strings.TrimSpace(name))) <= 40 {
		return base + ".log"
	}
	idBase := sanitizeExportName(containerID, 12)
	if idBase != "" {
		return idBase + ".log"
	}
	return "container.log"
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
		script := fmt.Sprintf(`POSIX path of (choose file name with prompt "Куда сохранить лог?" default name %s)`, appleScriptQuoted(defaultName))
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
$dialog.Title = 'Куда сохранить лог?'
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
		output, err := exec.Command("zenity", "--file-selection", "--save", "--confirm-overwrite", "--title=Куда сохранить лог?", "--filename="+defaultName).CombinedOutput()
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
