package osutil

import (
	"bytes"
	"errors"
	"fmt"
	"os/exec"
	"runtime"
	"strings"
)

func CopyClipboard(text string) error {
	switch runtime.GOOS {
	case "darwin":
		return runWithStdin("pbcopy", nil, text)
	case "windows":
		return runWithStdin("clip.exe", nil, text)
	case "linux":
		candidates := [][]string{
			{"wl-copy"},
			{"xclip", "-selection", "clipboard"},
			{"xsel", "--clipboard", "--input"},
		}
		for _, candidate := range candidates {
			if _, err := exec.LookPath(candidate[0]); err == nil {
				return runWithStdin(candidate[0], candidate[1:], text)
			}
		}
		return errors.New("no clipboard utility found (install wl-copy, xclip, or xsel)")
	default:
		return fmt.Errorf("clipboard unsupported on %s", runtime.GOOS)
	}
}

func Notify(title, body string) error {
	switch runtime.GOOS {
	case "darwin":
		script := fmt.Sprintf("display notification %q with title %q", body, title)
		return exec.Command("osascript", "-e", script).Run()
	case "linux":
		if _, err := exec.LookPath("notify-send"); err != nil {
			return err
		}
		return exec.Command("notify-send", "-a", "Easy Media Share", title, body).Run()
	case "windows":
		safeTitle := strings.ReplaceAll(title, "'", "''")
		safeBody := strings.ReplaceAll(body, "'", "''")
		script := fmt.Sprintf(
			"Add-Type -AssemblyName System.Windows.Forms; $n = New-Object System.Windows.Forms.NotifyIcon; $n.Icon = [System.Drawing.SystemIcons]::Information; $n.Visible = $true; $n.ShowBalloonTip(4000, '%s', '%s', [System.Windows.Forms.ToolTipIcon]::Info); Start-Sleep -Seconds 2; $n.Dispose()",
			safeTitle, safeBody,
		)
		return exec.Command("powershell", "-NoProfile", "-WindowStyle", "Hidden", "-Command", script).Run()
	default:
		return nil
	}
}

func runWithStdin(name string, args []string, input string) error {
	cmd := exec.Command(name, args...)
	cmd.Stdin = bytes.NewBufferString(input)
	return cmd.Run()
}
