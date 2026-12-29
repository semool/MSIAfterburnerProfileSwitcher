package main

import (
	"fmt"
	"log"
	"os/exec"
	"strings"
	"syscall"
	"time"

	"MSIAfterburnerProfileSwitcher/config"
	"MSIAfterburnerProfileSwitcher/logger"
	"MSIAfterburnerProfileSwitcher/trayicon"
	"MSIAfterburnerProfileSwitcher/watcher"

	"github.com/gen2brain/beeep"
	"github.com/getlantern/systray"
)

const (
	eventCoalesceInterval = 100 * time.Millisecond
	reconcileInterval     = 3 * time.Second
	profileRetryInterval  = 3 * time.Second
	commandWaitLimit      = 3 * time.Second
)

// runAfterburner waits for a short-lived command to finish and always reaps it.
// If Afterburner itself was launched and stays open, do not kill it or block
// monitoring forever. Its long-running process is still reaped asynchronously.
func runAfterburner(target, notify, exe, arg string) (<-chan error, error) {
	cmd := exec.Command(exe, arg)
	cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true}
	profile := strings.TrimPrefix(arg, "-Profile")
	if err := cmd.Start(); err != nil {
		return nil, fmt.Errorf("launch Afterburner for profile %s: %w", profile, err)
	}
	finished := make(chan error, 1)
	go func() { finished <- cmd.Wait() }()
	timer := time.NewTimer(commandWaitLimit)
	defer timer.Stop()
	select {
	case err := <-finished:
		if err != nil {
			return nil, fmt.Errorf("Afterburner command for profile %s: %w", profile, err)
		}
		log.Printf("Afterburner command completed successfully: profile %s", profile)
	case <-timer.C:
		log.Printf("Afterburner started with profile %s (command still running; application not confirmed)", profile)
		// Preserve the result for a later check; never kill Afterburner or
		// spawn repeated copies while its command is still running.
		return finished, nil
	}
	if strings.EqualFold(notify, "true") {
		beeep.AppName = "MSI Afterburner Profile Switcher"
		if err := beeep.Notify(fmt.Sprintf("Detected: %s", target), fmt.Sprintf("Applied profile: %s", profile), trayicon.IconData); err != nil {
			log.Printf("Failed to send notification: %v", err)
		}
	}
	return nil, nil
}

type profileState struct {
	currentProfile, currentPath, activeTarget string
	failedProfile, failedPath                 string
	retryAfter                                time.Time
	lastScanError                             string
	pendingResult                             <-chan error
}

// Only the monitoring worker modifies state. Never treat a scan error as an
// idle machine, and only record a command as issued if it was actually started.
func checkStateAndApplyProfile(cfg config.Config, state *profileState) {
	if state.pendingResult != nil {
		select {
		case err := <-state.pendingResult:
			state.pendingResult = nil
			if err != nil {
				log.Printf("Afterburner command for %s subsequently failed (will retry): %v", state.currentProfile, err)
				state.currentProfile, state.currentPath = "", ""
			} else {
				log.Printf("Afterburner command for %s finished successfully", state.currentProfile)
			}
		default:
		}
	}
	target, active, err := watcher.FirstActiveTarget(cfg.Overrides, state.activeTarget)
	if err != nil {
		if err.Error() != state.lastScanError {
			log.Printf("Could not check running processes; retaining current profile: %v", err)
		}
		state.lastScanError = err.Error()
		return
	}
	state.lastScanError = ""
	state.activeTarget = target
	desired := cfg.ProfileOff
	if active {
		desired = cfg.Overrides[target]
		if desired == "" {
			desired = cfg.ProfileOn
		}
	}
	if desired == state.currentProfile && cfg.AfterburnerPath == state.currentPath {
		return
	}
	if desired == state.failedProfile && cfg.AfterburnerPath == state.failedPath && time.Now().Before(state.retryAfter) {
		return
	}
	if target == "" {
		target = "None"
	}
	log.Printf("Running application detected: '%s', Desired profile: %s", target, strings.TrimPrefix(desired, "-Profile"))
	pending, err := runAfterburner(target, cfg.Notifications, cfg.AfterburnerPath, desired)
	if err != nil {
		log.Printf("Profile command failed (will retry): %v", err)
		state.failedProfile, state.failedPath = desired, cfg.AfterburnerPath
		state.retryAfter = time.Now().Add(profileRetryInterval)
		return
	}
	state.pendingResult = pending
	state.currentProfile, state.currentPath = desired, cfg.AfterburnerPath
	state.failedProfile, state.failedPath = "", ""
	state.retryAfter = time.Time{}
}

func startPollingMode(cfg config.Config) {
	log.Println("Starting in Polling Mode")
	var state profileState
	checkStateAndApplyProfile(cfg, &state)
	delay := time.Duration(cfg.DelaySeconds) * time.Second
	if delay <= 0 {
		delay = 5 * time.Second
	}
	ticker := time.NewTicker(delay)
	defer ticker.Stop()
	for range ticker.C {
		// Deliberately reload the configuration on every check, as before.
		checkStateAndApplyProfile(config.Load(), &state)
	}
}

func startEventMode(cfg config.Config) {
	log.Println("Starting in Event-Driven Mode")
	events := make(chan struct{}, 1)
	go func() {
		err := watcher.WatchEvents(func() {
			select {
			case events <- struct{}{}:
			default:
			}
		})
		log.Printf("Event watcher stopped (%v); continuing with periodic checks", err)
	}()
	var state profileState
	checkStateAndApplyProfile(cfg, &state)
	// Window events are not true process events. The inexpensive periodic scan
	// catches missed events and console/headless/minimized process start/exit.
	ticker := time.NewTicker(reconcileInterval)
	defer ticker.Stop()
	for {
		select {
		case <-events:
			// Fixed window, not a trailing debounce: continuous events cannot
			// starve the check. The buffered signal merges bursts of events.
			time.Sleep(eventCoalesceInterval)
			select {
			case <-events:
			default:
			}
		case <-ticker.C:
		}
		// Preserve live JSON reload; no cache or restart required.
		checkStateAndApplyProfile(config.Load(), &state)
	}
}

func main() { systray.Run(onReady, onExit) }

func onReady() {
	systray.SetIcon(trayicon.IconData)
	systray.SetTitle("MSI Afterburner Profile Switcher")
	systray.SetTooltip("MSI Afterburner Profile Switcher is running")
	mLog := systray.AddMenuItem("Show Log", "Open Log Window")
	mQuit := systray.AddMenuItem("Quit", "Quit this app")
	go func() {
		for {
			select {
			case <-mLog.ClickedCh:
				logger.OpenOrFocusLogWindow()
			case <-mQuit.ClickedCh:
				systray.Quit()
				return
			}
		}
	}()
	logger.InitLogger()
	log.Println("MSI Afterburner Profile Switcher started")
	cfg := config.Load()
	log.Println("Configuration successfully loaded")
	switch strings.ToLower(cfg.MonitoringMode) {
	case "poll":
		startPollingMode(cfg)
	case "event":
		startEventMode(cfg)
	}
}

func onExit() {}
