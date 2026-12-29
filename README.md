# MSIAfterburnerProfileSwitcher
A smart, event-driven utility for Windows that automatically applies MSI Afterburner profiles based on the application you are currently using.

## Description
MSIAfterburnerProfileSwitcher is a lightweight, background utility designed to automate your system's overclocking profiles. Instead of keeping your computer's GPU constantly overclocked, this script intelligently applies specific MSI Afterburner profiles when a designated application is running, prioritizing the foreground application.

When you launch a game or a demanding application from your configured list, the script instantly applies your "On" profile. When the last matching application closes, it reverts to your "Off" profile. A matching background application can keep its profile active. This ensures you get maximum performance when you need it and maintain efficiency and lower temperatures when you don't.

If multiple target applications are open, the script is smart enough to apply the correct profile for the application that is currently selected and in the foreground.

## Features
* **Dynamic Profile Switching:** Automatically applies overclocking profiles when a target application is active and reverts when it's not.
* **Foreground Priority:** Intelligently detects which application is currently in use and applies its specific profile, even with multiple target apps open.
* **Highly Configurable:** All settings, including Afterburner's path, profiles, and target applications, are managed in a simple config.json file.
* **Notifications:** Can send a Toast Notification when the Profile is changed.
* **Two Monitoring Modes:**
    * **Event (Default):** An event-driven mode that combines window-event bursts over 100 ms and performs a lightweight process reconciliation every 3 seconds to catch missed events.
    * **Poll:** A fallback mode that checks for active applications on a timed interval.
* **Exact Executable Matching:** Keys ending in `.exe` match only the full executable name of a running process, case-insensitively. Opening an executable in an editor or viewing its filename cannot trigger its profile. Other keywords retain legacy partial matching against process names and window titles.
* **Run as Administrator:** Includes an embedded manifest to ensure it always runs with the necessary permissions to control MSI Afterburner.

## How It Works
The application runs a continuous monitoring loop with the following priority:

1. **Foreground Check:** A native Toolhelp process snapshot identifies the foreground window's owning process. Its name is checked first, then its title (only for legacy keywords without `.exe`).
2. **Background Check:** The same snapshot is searched for matching running processes. When several match, the previously selected target is retained if still running; otherwise selection is deterministic (exact names, longer keywords, then alphabetical order). Visible window titles are only considered for legacy keywords, if no process matches.
3. **Default State:** If no target applications are found, it applies the default `profile_off`.

The application is state-aware and only sends a command when the desired profile or Afterburner path changes, or a previous command failed. Failed process scans retain the last requested profile. The configuration is reread at every check without requiring a restart for profile, target, notification or path changes. Monitoring mode and polling interval are selected at startup.

## Installation & Setup
### Prerequisites
_I have included the downloadable binarie for Windows, but if you want to build it yourself, you will need the following:_
1. **Go:** You must have Go (version 1.26.0 or newer) installed. You can download it from the [official Go website](https://go.dev/dl/).
2. **MSI Afterburner:** This utility requires MSI Afterburner to be installed and configured with at least two saved profiles (_e.g., Profile 1 for idle, Profile 2 for gaming_).

### Building the Application
1. Clone or Download the project files onto your computer.
2. Run **`BUILDEXE.cmd`** to compile.

### Manual Steps
1. **Install Resource Tool:** The project uses a manifest to request administrator privileges. You need `go-rsrc` to embed it. Install it with:
   * `go install github.com/akavel/rsrc@v0.10.2`
3. **Generate Resource File:** In the project's root directory, run `rsrc` to create the `.syso` file that the Go compiler will automatically embed:
   * `rsrc -arch amd64 -manifest main.manifest -ico trayicon/icon.ico -o resource_windows_amd64.syso`
3. **Build the Executable**:
   * `go build -trimpath -ldflags="-s -w -H windowsgui" -o MSIAfterburnerProfileSwitcher.exe`

## Configuration
The application is controlled by the `MSIAfterburnerProfileSwitcher.json` file, which will be created with default values on the first run.
A complete Example Config is placed in the config dir in this Repository: [Complete Example Config](https://github.com/semool/MSIAfterburnerProfileSwitcher/blob/main/config/MSIAfterburnerProfileSwitcher-Example.json)

```json
{
    "afterburner_path": "C:\\Program Files (x86)\\MSI Afterburner\\MSIAfterburner.exe",
    "notifications": "true",
    "profile_on": "-Profile2",
    "profile_off": "-Profile1",
    "delay_seconds": 5,
    "monitoring_mode": "event",
    "overrides": {
        "mygame": "-Profile4",
        "another_app.exe": "-Profile1",
        "My Window Title": ""
    }
}
```

* **afterburner_path:** The full path to your MSIAfterburner.exe. You must use double backslashes (\\) in the path.
* **notifications:** Enable `true` or disable `false` the Toast Notifications 
* **profile_on:** The default profile to apply when a target application is found but doesn't have a specific override.
* **profile_off:** The profile to apply when no target applications are active.
* **delay_seconds:** (Only used in poll mode) The number of seconds to wait between checks.
* **monitoring_mode:** Can be "event" (recommended) or "poll". 
  * "event" mode uses system hooks plus periodic reconciliation every 3 seconds; "poll" uses the configured `delay_seconds` interval.
* **overrides:** This is your list of target applications and their specific profiles.
    * A key ending in `.exe` must match the complete running executable name (case-insensitive). For other keys, legacy partial process and window-title matching is preserved. Use full `.exe` names for execution-only detection.
    * The value is the specific profile to apply (e.g., "-Profile4"). If you leave the value as an empty string (""), the default profile_on will be used for that target.
## Usage
1. Configure your `MSIAfterburnerProfileSwitcher.json` file with your desired settings and targets.
2. Run the compiled `MSIAfterburnerProfileSwitcher.exe` file.
3. The application will request administrator privileges (if not already elevated) and start monitoring in the background.
4. When running the application will have a Trayicon with Context Menu. You can stop the App or open a window to show the Log Output.
5. For best results, add the executable to your Windows startup folder so it runs automatically when you log in.
