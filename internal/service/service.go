package service

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
)

// GenerateSystemdUnit generates a systemd service file string for Linux
func GenerateSystemdUnit(execPath, user string) string {
	workDir := filepath.Dir(execPath)
	return fmt.Sprintf(`[Unit]
Description=DownForge Download Manager Service
After=network.target network-online.target
Wants=network-online.target

[Service]
Type=simple
User=%s
WorkingDirectory=%s
ExecStart=%s -port 27490
Restart=always
RestartSec=5s
LimitNOFILE=65536

# Environment
Environment=DOWNFORGE_PORT=27490

[Install]
WantedBy=multi-user.target
`, user, workDir, execPath)
}

// InstallLinuxService installs the current binary as a systemd service
func InstallLinuxService() error {
	if runtime.GOOS != "linux" {
		return fmt.Errorf("systemd service install is only supported on Linux")
	}

	execPath, err := os.Executable()
	if err != nil {
		return fmt.Errorf("failed to determine executable path: %w", err)
	}
	execPath, err = filepath.EvalSymlinks(execPath)
	if err != nil {
		return fmt.Errorf("failed to resolve executable path: %w", err)
	}

	currentUser := os.Getenv("SUDO_USER")
	if currentUser == "" {
		currentUser = os.Getenv("USER")
	}
	if currentUser == "" {
		currentUser = "root"
	}

	// Copy installation files into /opt/downforge
	installDir := "/opt/downforge"
	targetExec := filepath.Join(installDir, "downforge")
	if err := exec.Command("sudo", "mkdir", "-p", filepath.Join(installDir, "web")).Run(); err != nil {
		return fmt.Errorf("failed to create %s: %w", installDir, err)
	}
	if execPath != targetExec {
		if err := exec.Command("sudo", "cp", "-f", execPath, targetExec).Run(); err != nil {
			return fmt.Errorf("failed to copy binary to %s: %w", targetExec, err)
		}
		_ = exec.Command("sudo", "chmod", "0755", targetExec).Run()
	}

	// Copy web/dist alongside /opt/downforge/web/dist if present next to the source binary
	srcDist := filepath.Join(filepath.Dir(execPath), "web", "dist")
	if fi, statErr := os.Stat(srcDist); statErr == nil && fi.IsDir() {
		targetDist := filepath.Join(installDir, "web", "dist")
		if srcDist != targetDist {
			_ = exec.Command("sudo", "rm", "-rf", targetDist).Run()
			_ = exec.Command("sudo", "cp", "-r", srcDist, targetDist).Run()
		}
	}

	_ = exec.Command("sudo", "ln", "-sfn", targetExec, "/usr/local/bin/downforge").Run()

	serviceContent := GenerateSystemdUnit(targetExec, currentUser)
	servicePath := "/etc/systemd/system/downforge.service"

	err = os.WriteFile("/tmp/downforge.service", []byte(serviceContent), 0644)
	if err != nil {
		return fmt.Errorf("failed to write temp service file: %w", err)
	}

	cmd := exec.Command("sudo", "cp", "/tmp/downforge.service", servicePath)
	if err := cmd.Run(); err != nil {
		return fmt.Errorf("failed to copy service to %s (requires sudo): %w", servicePath, err)
	}

	_ = exec.Command("sudo", "systemctl", "daemon-reload").Run()
	_ = exec.Command("sudo", "systemctl", "enable", "--now", "downforge.service").Run()

	return nil
}

// UninstallLinuxService disables and removes the systemd service
func UninstallLinuxService() error {
	if runtime.GOOS != "linux" {
		return fmt.Errorf("systemd uninstall is only supported on Linux")
	}

	_ = exec.Command("sudo", "systemctl", "stop", "downforge.service").Run()
	_ = exec.Command("sudo", "systemctl", "disable", "downforge.service").Run()
	_ = exec.Command("sudo", "rm", "-f", "/etc/systemd/system/downforge.service").Run()
	_ = exec.Command("sudo", "systemctl", "daemon-reload").Run()

	return nil
}
