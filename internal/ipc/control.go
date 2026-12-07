package ipc

import (
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"time"

	"github.com/cheng-zhangpei/watermark-enhance/internal/platform"
)

func Status(root, service string) Health {
	code, data, err := Call(root, service, "/health", nil, 500*time.Millisecond)
	var info Health
	if err == nil && code == http.StatusOK && json.Unmarshal(data, &info) == nil && info.Service == service {
		return info
	}
	return Health{Service: service, Status: "stopped"}
}

func Start(root, service string) (Health, error) {
	if info := Status(root, service); info.Status == "running" {
		if info.Implementation != "go" {
			return Health{}, fmt.Errorf("%s is still running an older worker; use wmctl stop %s first", service, service)
		}
		if service == "image" && os.Getenv("WATERMARK_PAGE_REFERENCE") != "" && info.PageURL == "" {
			return Health{}, fmt.Errorf("image worker started without a page; restart it to load the page configuration")
		}
		if service == "image" && os.Getenv("WATERMARK_DESKTOP_ID") != "" && info.Desktop != "active" {
			return Health{}, fmt.Errorf("desktop watermark is inactive; restart the image worker to load the desktop configuration")
		}
		return info, nil
	}
	if err := os.MkdirAll(root, 0700); err != nil {
		return Health{}, err
	}
	logPath := filepath.Join(root, service+".log")
	log, err := os.OpenFile(logPath, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0600)
	if err != nil {
		return Health{}, err
	}
	defer log.Close()
	executable, err := os.Executable()
	if err != nil {
		return Health{}, err
	}
	cmd := exec.Command(executable, "service-run", service)
	cmd.Env = append(os.Environ(), "WATERMARK_RUNTIME_DIR="+root)
	cmd.Stdout, cmd.Stderr = log, log
	platform.Detach(cmd)
	if err := cmd.Start(); err != nil {
		return Health{}, err
	}
	finished := make(chan error, 1)
	go func() { finished <- cmd.Wait() }()
	startupTimeout := 8 * time.Second
	if service == "image" && (os.Getenv("WATERMARK_PAGE_REFERENCE") != "" || os.Getenv("WATERMARK_DESKTOP_ID") != "") {
		startupTimeout = 30 * time.Second
	}
	deadline := time.Now().Add(startupTimeout)
	var exitError error
	for time.Now().Before(deadline) {
		if info := Status(root, service); info.Status == "running" && info.Implementation == "go" {
			return info, nil
		}
		select {
		case exitError = <-finished:
			// A concurrent start may have won the OS lock and be starting.
			finished = nil
		case <-time.After(100 * time.Millisecond):
		}
	}
	if finished != nil {
		_ = cmd.Process.Kill()
	}
	if exitError != nil {
		return Health{}, fmt.Errorf("could not start %s: %w; see %s", service, exitError, logPath)
	}
	return Health{}, fmt.Errorf("could not start %s; see %s", service, logPath)
}

func Stop(root, service string) (Health, error) {
	before := Status(root, service)
	if before.Status == "stopped" {
		return before, nil
	}
	code, _, err := Call(root, service, "/shutdown", struct{}{}, 2*time.Second)
	if err != nil || code != http.StatusOK {
		return Health{}, fmt.Errorf("could not stop %s", service)
	}
	deadline := time.Now().Add(8 * time.Second)
	for time.Now().Before(deadline) {
		if _, err := os.Stat(StatePath(root, service)); os.IsNotExist(err) {
			return Health{Service: service, Status: "stopped"}, nil
		}
		time.Sleep(100 * time.Millisecond)
	}
	return Health{}, fmt.Errorf("%s is still stopping; an operation may be finishing", service)
}
