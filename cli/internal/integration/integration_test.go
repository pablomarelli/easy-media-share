package integration_test

import (
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/pablomarelli/easy-media-share/cli/internal/integration"
)

func TestInstallAndUninstallLinux(t *testing.T) {
	t.Parallel()
	home := t.TempDir()
	inst := integration.Installer{
		GOOS:       "linux",
		HomeDir:    home,
		BinaryPath: "/usr/local/bin/ems",
	}

	paths, err := inst.Install()
	if err != nil {
		t.Fatalf("install linux: %v", err)
	}
	if len(paths) != 3 {
		t.Fatalf("expected 3 linux integration files, got %v", paths)
	}
	for _, p := range paths {
		if _, err := os.Stat(p); err != nil {
			t.Fatalf("expected file %s to exist: %v", p, err)
		}
	}
	if st := inst.CheckStatus(); !st.Installed || len(st.Paths) != 3 {
		t.Fatalf("unexpected status after install: %#v", st)
	}

	removed, err := inst.Uninstall()
	if err != nil {
		t.Fatalf("uninstall linux: %v", err)
	}
	if len(removed) != 3 {
		t.Fatalf("expected 3 removed paths, got %v", removed)
	}
	if st := inst.CheckStatus(); st.Installed {
		t.Fatalf("expected uninstalled status, got %#v", st)
	}
}

func TestInstallAndUninstallMacOS(t *testing.T) {
	t.Parallel()
	home := t.TempDir()
	inst := integration.Installer{
		GOOS:       "darwin",
		HomeDir:    home,
		BinaryPath: "/usr/local/bin/ems",
	}

	paths, err := inst.Install()
	if err != nil {
		t.Fatalf("install macOS: %v", err)
	}
	if len(paths) != 1 {
		t.Fatalf("expected 1 workflow bundle, got %v", paths)
	}
	if _, err := os.Stat(filepath.Join(paths[0], "Contents", "document.wflow")); err != nil {
		t.Fatalf("missing document.wflow: %v", err)
	}

	removed, err := inst.Uninstall()
	if err != nil {
		t.Fatalf("uninstall macOS: %v", err)
	}
	if !slices.Equal(removed, paths) {
		t.Fatalf("expected removed %v, got %v", paths, removed)
	}
	if st := inst.CheckStatus(); st.Installed {
		t.Fatalf("expected uninstalled macOS status, got %#v", st)
	}
}

func TestInstallAndUninstallWindows(t *testing.T) {
	t.Parallel()
	appData := t.TempDir()
	var calls [][]string
	inst := integration.Installer{
		GOOS:       "windows",
		AppDataDir: appData,
		BinaryPath: `C:\Tools\ems.exe`,
		RunCommand: func(name string, args ...string) error {
			calls = append(calls, append([]string{name}, args...))
			return nil
		},
	}

	installed, err := inst.Install()
	if err != nil {
		t.Fatalf("install windows: %v", err)
	}
	if len(installed) != 2 || len(calls) != 2 {
		t.Fatalf("unexpected windows install result: installed=%v calls=%v", installed, calls)
	}
	if _, err := os.Stat(installed[1]); err != nil {
		t.Fatalf("expected SendTo script: %v", err)
	}

	removed, err := inst.Uninstall()
	if err != nil {
		t.Fatalf("uninstall windows: %v", err)
	}
	if len(removed) != 2 {
		t.Fatalf("expected 2 windows artifacts removed, got %v", removed)
	}
	if st := inst.CheckStatus(); st.Installed {
		t.Fatalf("expected uninstalled windows status, got %#v", st)
	}
}
