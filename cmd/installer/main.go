package main

import (
	"embed"
	"flag"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"unsafe"
)

//go:embed payload/*
var payloadFS embed.FS

const (
	appName    = "PlayArena"
	appVersion = "1.0.0"
	publisher  = "PlayArena Software"

	mbOK          = 0x00000000
	mbYesNo       = 0x00000004
	mbIconInfo    = 0x00000040
	mbIconWarn    = 0x00000030
	mbIconError   = 0x00000010
	idYes         = 6
)

var (
	user32      = syscall.NewLazyDLL("user32.dll")
	messageBoxW = user32.NewProc("MessageBoxW")
)

func msgBox(title, text string, flags uintptr) int {
	tPtr, _ := syscall.UTF16PtrFromString(title)
	bPtr, _ := syscall.UTF16PtrFromString(text)
	ret, _, _ := messageBoxW.Call(0, uintptr(unsafe.Pointer(bPtr)), uintptr(unsafe.Pointer(tPtr)), flags)
	return int(ret)
}

func runHiddenPS(script string) error {
	cmd := exec.Command("powershell.exe", "-NoProfile", "-ExecutionPolicy", "Bypass", "-WindowStyle", "Hidden", "-Command", script)
	cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true}
	out, err := cmd.CombinedOutput()
	if err != nil {
		return fmt.Errorf("%v: %s", err, strings.TrimSpace(string(out)))
	}
	return nil
}

func defaultInstallDir() string {
	if localApp := strings.TrimSpace(os.Getenv("LOCALAPPDATA")); localApp != "" {
		return filepath.Join(localApp, "Programs", appName)
	}
	return `C:\PlayArena`
}

func defaultDataDir() string {
	if localApp := strings.TrimSpace(os.Getenv("LOCALAPPDATA")); localApp != "" {
		return filepath.Join(localApp, appName)
	}
	return defaultInstallDir()
}

func stopRunningPlayArena() {
	for _, img := range []string{"PlayArena.exe", "playarena-cli.exe", "playarena.exe"} {
		c := exec.Command("taskkill.exe", "/IM", img, "/F")
		c.SysProcAttr = &syscall.SysProcAttr{HideWindow: true}
		_ = c.Run()
	}
}

func copySelfAsUninstaller(dest string) error {
	selfPath, err := os.Executable()
	if err != nil {
		return err
	}
	data, err := os.ReadFile(selfPath)
	if err != nil {
		return err
	}
	return os.WriteFile(dest, data, 0755)
}

func psQuote(s string) string {
	return "'" + strings.ReplaceAll(s, "'", "''") + "'"
}

func createShortcutsAndRegistry(installDir, dataDir, uninstallerPath string) error {
	icoPath := filepath.Join(installDir, "playarena.ico")
	guiExe := filepath.Join(installDir, "PlayArena.exe")
	cliExe := filepath.Join(installDir, "playarena-cli.exe")

	script := fmt.Sprintf(`
$ErrorActionPreference = 'Stop'
$ws = New-Object -ComObject WScript.Shell
$desktop = [Environment]::GetFolderPath('Desktop')
$startMenu = Join-Path ([Environment]::GetFolderPath('Programs')) %s
New-Item -ItemType Directory -Force -Path $startMenu | Out-Null

function Make-Link($lnkPath, $target, $args, $workDir, $icon, $desc) {
  $sc = $ws.CreateShortcut($lnkPath)
  $sc.TargetPath = $target
  if ($args) { $sc.Arguments = $args }
  if ($workDir) { $sc.WorkingDirectory = $workDir }
  if ($icon -and (Test-Path $icon)) { $sc.IconLocation = $icon }
  if ($desc) { $sc.Description = $desc }
  $sc.Save()
}

Make-Link (Join-Path $desktop 'PlayArena.lnk') %s '-desktop' %s %s 'Launch PlayArena Desktop Portal'
Make-Link (Join-Path $startMenu 'PlayArena Desktop.lnk') %s '-desktop' %s %s 'Launch PlayArena Desktop Portal'
Make-Link (Join-Path $startMenu 'PlayArena LAN & Mobile Server.lnk') %s '' %s %s 'Start PlayArena Server Console for LAN & Mobile Access'
Make-Link (Join-Path $startMenu 'PlayArena Data Folder.lnk') %s '' %s %s 'Open PlayArena Database & Logs Folder'
Make-Link (Join-Path $startMenu 'Uninstall PlayArena.lnk') %s '--uninstall' %s %s 'Uninstall PlayArena Software'

$regPath = 'HKCU:\Software\Microsoft\Windows\CurrentVersion\Uninstall\PlayArena'
New-Item -Path $regPath -Force | Out-Null
Set-ItemProperty -Path $regPath -Name 'DisplayName' -Value 'PlayArena Center Management'
Set-ItemProperty -Path $regPath -Name 'DisplayVersion' -Value %s
Set-ItemProperty -Path $regPath -Name 'Publisher' -Value %s
Set-ItemProperty -Path $regPath -Name 'DisplayIcon' -Value %s
Set-ItemProperty -Path $regPath -Name 'InstallLocation' -Value %s
Set-ItemProperty -Path $regPath -Name 'UninstallString' -Value ('"' + %s + '" --uninstall')
Set-ItemProperty -Path $regPath -Name 'NoModify' -Value 1 -Type DWord
Set-ItemProperty -Path $regPath -Name 'NoRepair' -Value 1 -Type DWord
`,
		psQuote(appName),
		psQuote(guiExe), psQuote(installDir), psQuote(icoPath),
		psQuote(guiExe), psQuote(installDir), psQuote(icoPath),
		psQuote(cliExe), psQuote(installDir), psQuote(icoPath),
		psQuote(dataDir), psQuote(dataDir), psQuote(icoPath),
		psQuote(uninstallerPath), psQuote(installDir), psQuote(icoPath),
		psQuote(appVersion), psQuote(publisher), psQuote(icoPath), psQuote(installDir), psQuote(uninstallerPath),
	)
	return runHiddenPS(script)
}

func doInstall(installDir string, silent bool) error {
	dataDir := defaultDataDir()
	if !silent {
		msg := fmt.Sprintf(
			"Install PlayArena Center Management v%s?\n\n"+
				"Install Folder:\n  %s\n\n"+
				"Database & Logs Folder:\n  %s\n\n"+
				"Includes:\n"+
				"  • Desktop Application (Swimming Pool, Kids Play & Dynamic Facilities)\n"+
				"  • Staff Mobile QR Gate Scanner & Member Mobile Pass Server\n"+
				"  • Desktop & Start Menu Shortcuts + Windows Add/Remove Entry",
			appVersion, installDir, dataDir,
		)
		if msgBox("PlayArena Setup", msg, mbYesNo|mbIconInfo) != idYes {
			return nil
		}
	}

	stopRunningPlayArena()
	if err := os.MkdirAll(installDir, 0755); err != nil {
		return err
	}
	if err := os.MkdirAll(dataDir, 0755); err != nil {
		return err
	}

	entries, err := fs.ReadDir(payloadFS, "payload")
	if err != nil {
		return err
	}
	for _, e := range entries {
		if e.IsDir() || e.Name() == ".gitkeep" {
			continue
		}
		b, err := payloadFS.ReadFile("payload/" + e.Name())
		if err != nil {
			return err
		}
		if err := os.WriteFile(filepath.Join(installDir, e.Name()), b, 0755); err != nil {
			return err
		}
	}

	uninstallerPath := filepath.Join(installDir, "Uninstall-PlayArena.exe")
	if err := copySelfAsUninstaller(uninstallerPath); err != nil {
		return err
	}
	if err := createShortcutsAndRegistry(installDir, dataDir, uninstallerPath); err != nil {
		return err
	}

	if !silent {
		ans := msgBox(
			"PlayArena Setup Complete",
			"PlayArena has been installed successfully!\n\nLaunch PlayArena Desktop now?",
			mbYesNo|mbIconInfo,
		)
		if ans == idYes {
			cmd := exec.Command(filepath.Join(installDir, "PlayArena.exe"), "-desktop")
			cmd.Dir = installDir
			_ = cmd.Start()
		}
	}
	return nil
}

func doUninstall(silent bool) error {
	selfPath, _ := os.Executable()
	installDir := filepath.Dir(selfPath)
	if !silent {
		msg := fmt.Sprintf(
			"Uninstall PlayArena from:\n  %s\n\n"+
				"Note: Your database & audit logs in %s are preserved safely.",
			installDir, defaultDataDir(),
		)
		if msgBox("Uninstall PlayArena", msg, mbYesNo|mbIconWarn) != idYes {
			return nil
		}
	}

	stopRunningPlayArena()
	script := fmt.Sprintf(`
$desktop = [Environment]::GetFolderPath('Desktop')
Remove-Item -Force -ErrorAction SilentlyContinue (Join-Path $desktop 'PlayArena.lnk')
$startMenu = Join-Path ([Environment]::GetFolderPath('Programs')) %s
Remove-Item -Recurse -Force -ErrorAction SilentlyContinue $startMenu
Remove-Item -Path 'HKCU:\Software\Microsoft\Windows\CurrentVersion\Uninstall\PlayArena' -Force -ErrorAction SilentlyContinue
`, psQuote(appName))
	_ = runHiddenPS(script)

	// Schedule removal of install directory after this process exits
	cmdLine := fmt.Sprintf(`ping 127.0.0.1 -n 3 > nul & rmdir /s /q "%s"`, installDir)
	c := exec.Command("cmd.exe", "/C", cmdLine)
	c.SysProcAttr = &syscall.SysProcAttr{HideWindow: true}
	_ = c.Start()

	if !silent {
		msgBox("PlayArena Uninstalled", "PlayArena has been removed from your computer.", mbOK|mbIconInfo)
	}
	return nil
}

func main() {
	silentFlag := flag.Bool("silent", false, "Run install/uninstall without prompts")
	dirFlag := flag.String("dir", defaultInstallDir(), "Target installation directory")
	uninstallFlag := flag.Bool("uninstall", false, "Uninstall PlayArena")
	flag.Parse()

	selfPath, _ := os.Executable()
	if !*uninstallFlag && strings.HasPrefix(strings.ToLower(filepath.Base(selfPath)), "uninstall-") {
		*uninstallFlag = true
	}

	var err error
	if *uninstallFlag {
		err = doUninstall(*silentFlag)
	} else {
		err = doInstall(*dirFlag, *silentFlag)
	}
	if err != nil {
		if !*silentFlag {
			msgBox("PlayArena Setup Error", err.Error(), mbOK|mbIconError)
		}
		os.Exit(1)
	}
}
