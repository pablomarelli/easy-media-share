package integration

import (
	"encoding/xml"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
)

type Status struct {
	OS        string
	Installed bool
	Paths     []string
}

type Installer struct {
	GOOS       string
	HomeDir    string
	AppDataDir string
	BinaryPath string
	RunCommand func(name string, args ...string) error
}

func Default(binaryPath string) (Installer, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return Installer{}, fmt.Errorf("resolve home directory: %w", err)
	}
	return Installer{
		GOOS:       runtime.GOOS,
		HomeDir:    home,
		AppDataDir: os.Getenv("APPDATA"),
		BinaryPath: binaryPath,
		RunCommand: func(name string, args ...string) error {
			return exec.Command(name, args...).Run()
		},
	}, nil
}

func (i Installer) Install() ([]string, error) {
	switch i.GOOS {
	case "darwin":
		return i.installMacOS()
	case "linux":
		return i.installLinux()
	case "windows":
		return i.installWindows()
	default:
		return nil, fmt.Errorf("OS integration is not supported on %s", i.GOOS)
	}
}

func (i Installer) Uninstall() ([]string, error) {
	switch i.GOOS {
	case "darwin":
		return i.uninstallMacOS()
	case "linux":
		return i.uninstallLinux()
	case "windows":
		return i.uninstallWindows()
	default:
		return nil, fmt.Errorf("OS integration is not supported on %s", i.GOOS)
	}
}

func (i Installer) CheckStatus() Status {
	st := Status{OS: i.GOOS}
	switch i.GOOS {
	case "darwin":
		p := i.macWorkflowPath()
		if _, err := os.Stat(p); err == nil {
			st.Installed = true
			st.Paths = []string{p}
		}
	case "linux":
		for _, p := range i.linuxPaths() {
			if _, err := os.Stat(p); err == nil {
				st.Installed = true
				st.Paths = append(st.Paths, p)
			}
		}
	case "windows":
		p := i.winSendToPath()
		if p != "" {
			if _, err := os.Stat(p); err == nil {
				st.Installed = true
				st.Paths = append(st.Paths, p)
			}
		}
	}
	return st
}

// --- macOS: Finder Quick Action (.workflow) ---

func (i Installer) macWorkflowPath() string {
	return filepath.Join(i.HomeDir, "Library", "Services", "Share with Easy Media Share.workflow")
}

func (i Installer) installMacOS() ([]string, error) {
	workflowDir := i.macWorkflowPath()
	contentsDir := filepath.Join(workflowDir, "Contents")
	if err := os.MkdirAll(contentsDir, 0o755); err != nil {
		return nil, fmt.Errorf("create Quick Action directory: %w", err)
	}

	infoPlist := `<?xml version="1.0" encoding="UTF-8"?>
<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">
<plist version="1.0">
<dict>
	<key>NSServices</key>
	<array>
		<dict>
			<key>NSMenuItem</key>
			<dict>
				<key>default</key>
				<string>Share with Easy Media Share</string>
			</dict>
			<key>NSMessage</key>
			<string>runWorkflowAsService</string>
			<key>NSSendFileTypes</key>
			<array>
				<string>public.item</string>
			</array>
		</dict>
	</array>
</dict>
</plist>
`
	shellCmd := fmt.Sprintf("%s share \"$@\"", shellQuote(i.BinaryPath))
	escapedCmd := xmlEscape(shellCmd)
	documentWflow := fmt.Sprintf(`<?xml version="1.0" encoding="UTF-8"?>
<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">
<plist version="1.0">
<dict>
	<key>AMApplicationBuild</key>
	<string>523</string>
	<key>AMApplicationVersion</key>
	<string>2.10</string>
	<key>AMDocumentVersion</key>
	<string>2</string>
	<key>actions</key>
	<array>
		<dict>
			<key>action</key>
			<dict>
				<key>AMAccepts</key>
				<dict>
					<key>Container</key>
					<string>List</string>
					<key>Optional</key>
					<true/>
					<key>Types</key>
					<array>
						<string>com.apple.cocoa.path</string>
					</array>
				</dict>
				<key>AMActionVersion</key>
				<string>2.0.3</string>
				<key>AMBundleIdentifier</key>
				<string>com.apple.RunShellScript</string>
				<key>AMName</key>
				<string>Run Shell Script</string>
				<key>ActionBundlePath</key>
				<string>/System/Library/Automator/Run Shell Script.action</string>
				<key>ActionName</key>
				<string>Run Shell Script</string>
				<key>ActionParameters</key>
				<dict>
					<key>COMMAND_STRING</key>
					<string>%s</string>
					<key>CheckedForUserDefaultShell</key>
					<true/>
					<key>inputMethod</key>
					<integer>1</integer>
					<key>shell</key>
					<string>/bin/zsh</string>
					<key>source</key>
					<string></string>
				</dict>
				<key>BundleIdentifier</key>
				<string>com.apple.RunShellScript</string>
				<key>CFBundleVersion</key>
				<string>2.0.3</string>
			</dict>
		</dict>
	</array>
	<key>workflowMetaData</key>
	<dict>
		<key>serviceApplicationBundleID</key>
		<string>com.apple.finder</string>
		<key>serviceApplicationPath</key>
		<string>/System/Library/CoreServices/Finder.app</string>
		<key>serviceInputTypeIdentifier</key>
		<string>com.apple.Automator.fileSystemObject</string>
		<key>serviceOutputTypeIdentifier</key>
		<string>com.apple.Automator.nothing</string>
		<key>workflowTypeIdentifier</key>
		<string>com.apple.Automator.servicesMenu</string>
	</dict>
</dict>
</plist>
`, escapedCmd)

	if err := os.WriteFile(filepath.Join(contentsDir, "Info.plist"), []byte(infoPlist), 0o644); err != nil {
		return nil, fmt.Errorf("write Info.plist: %w", err)
	}
	if err := os.WriteFile(filepath.Join(contentsDir, "document.wflow"), []byte(documentWflow), 0o644); err != nil {
		return nil, fmt.Errorf("write document.wflow: %w", err)
	}
	return []string{workflowDir}, nil
}

func (i Installer) uninstallMacOS() ([]string, error) {
	p := i.macWorkflowPath()
	if _, err := os.Stat(p); os.IsNotExist(err) {
		return nil, nil
	}
	if err := os.RemoveAll(p); err != nil {
		return nil, fmt.Errorf("remove Quick Action: %w", err)
	}
	return []string{p}, nil
}

// --- Linux: Nautilus script + Dolphin ServiceMenu + XDG .desktop ---

func (i Installer) linuxPaths() []string {
	localShare := filepath.Join(i.HomeDir, ".local", "share")
	return []string{
		filepath.Join(localShare, "nautilus", "scripts", "Share with Easy Media Share"),
		filepath.Join(localShare, "kio", "servicemenus", "easy-media-share.desktop"),
		filepath.Join(localShare, "applications", "easy-media-share-cli.desktop"),
	}
}

func (i Installer) installLinux() ([]string, error) {
	paths := i.linuxPaths()
	nautilusPath, dolphinPath, appPath := paths[0], paths[1], paths[2]

	if err := os.MkdirAll(filepath.Dir(nautilusPath), 0o755); err != nil {
		return nil, fmt.Errorf("create nautilus scripts dir: %w", err)
	}
	nautilusScript := fmt.Sprintf("#!/bin/sh\nexec %s share \"$@\"\n", shellQuote(i.BinaryPath))
	if err := os.WriteFile(nautilusPath, []byte(nautilusScript), 0o755); err != nil {
		return nil, fmt.Errorf("write nautilus script: %w", err)
	}

	if err := os.MkdirAll(filepath.Dir(dolphinPath), 0o755); err != nil {
		return nil, fmt.Errorf("create dolphin servicemenus dir: %w", err)
	}
	dolphinDesktop := fmt.Sprintf(`[Desktop Entry]
Type=Service
MimeType=all/allfiles;
Actions=shareWithEMS;
X-KDE-Priority=TopLevel

[Desktop Action shareWithEMS]
Name=Share with Easy Media Share
Icon=emblem-shared
Exec=%s share %%F
`, desktopQuote(i.BinaryPath))
	if err := os.WriteFile(dolphinPath, []byte(dolphinDesktop), 0o755); err != nil {
		return nil, fmt.Errorf("write dolphin service menu: %w", err)
	}

	if err := os.MkdirAll(filepath.Dir(appPath), 0o755); err != nil {
		return nil, fmt.Errorf("create applications dir: %w", err)
	}
	appDesktop := fmt.Sprintf(`[Desktop Entry]
Type=Application
Name=Share with Easy Media Share
Comment=Upload files to Easy Media Share and copy the public link
Exec=%s share %%F
Icon=emblem-shared
Terminal=false
NoDisplay=true
MimeType=application/octet-stream;image/*;video/*;audio/*;application/pdf;text/plain;
`, desktopQuote(i.BinaryPath))
	if err := os.WriteFile(appPath, []byte(appDesktop), 0o644); err != nil {
		return nil, fmt.Errorf("write desktop entry: %w", err)
	}

	return paths, nil
}

func (i Installer) uninstallLinux() ([]string, error) {
	var removed []string
	for _, p := range i.linuxPaths() {
		if _, err := os.Stat(p); err == nil {
			if err := os.Remove(p); err != nil {
				return removed, fmt.Errorf("remove %s: %w", p, err)
			}
			removed = append(removed, p)
		}
	}
	return removed, nil
}

// --- Windows: HKCU Explorer context menu + SendTo batch wrapper ---

const winRegKey = `HKCU\Software\Classes\*\shell\EasyMediaShare`

func (i Installer) winSendToPath() string {
	if i.AppDataDir == "" {
		return ""
	}
	return filepath.Join(i.AppDataDir, "Microsoft", "Windows", "SendTo", "Easy Media Share.cmd")
}

func (i Installer) installWindows() ([]string, error) {
	var installed []string

	if i.RunCommand != nil {
		if err := i.RunCommand("reg", "add", winRegKey, "/ve", "/d", "Share with Easy Media Share", "/f"); err != nil {
			return nil, fmt.Errorf("register Explorer context menu: %w", err)
		}
		cmdVal := fmt.Sprintf(`"%s" share "%%1"`, i.BinaryPath)
		if err := i.RunCommand("reg", "add", winRegKey+`\command`, "/ve", "/d", cmdVal, "/f"); err != nil {
			return nil, fmt.Errorf("register Explorer command: %w", err)
		}
		installed = append(installed, winRegKey)
	}

	if sendTo := i.winSendToPath(); sendTo != "" {
		if err := os.MkdirAll(filepath.Dir(sendTo), 0o755); err != nil {
			return installed, fmt.Errorf("create SendTo directory: %w", err)
		}
		script := fmt.Sprintf("@echo off\r\n\"%s\" share %%*\r\n", i.BinaryPath)
		if err := os.WriteFile(sendTo, []byte(script), 0o644); err != nil {
			return installed, fmt.Errorf("write SendTo script: %w", err)
		}
		installed = append(installed, sendTo)
	}
	return installed, nil
}

func (i Installer) uninstallWindows() ([]string, error) {
	var removed []string
	if i.RunCommand != nil {
		if err := i.RunCommand("reg", "delete", winRegKey, "/f"); err == nil {
			removed = append(removed, winRegKey)
		}
	}
	if sendTo := i.winSendToPath(); sendTo != "" {
		if _, err := os.Stat(sendTo); err == nil {
			if err := os.Remove(sendTo); err != nil {
				return removed, fmt.Errorf("remove SendTo script: %w", err)
			}
			removed = append(removed, sendTo)
		}
	}
	return removed, nil
}

func shellQuote(value string) string {
	return "'" + strings.ReplaceAll(value, "'", `'\''`) + "'"
}

func desktopQuote(value string) string {
	escaped := strings.ReplaceAll(value, `\`, `\\`)
	escaped = strings.ReplaceAll(escaped, `"`, `\"`)
	return `"` + escaped + `"`
}

func xmlEscape(value string) string {
	var b strings.Builder
	_ = xml.EscapeText(&b, []byte(value))
	return b.String()
}
