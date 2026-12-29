package watcher

import (
	"sort"
	"strings"
)

type target struct {
	key      string
	keyword  string
	exactExe bool
}

// Compile target names once per check. Exact executable names take precedence;
// the longest legacy keyword wins over a shorter overlapping keyword.
func makeTargets(overrides map[string]string) []target {
	targets := make([]target, 0, len(overrides))
	for key := range overrides {
		keyword := strings.ToLower(strings.TrimSpace(key))
		if keyword == "" {
			continue
		}
		targets = append(targets, target{key: key, keyword: keyword, exactExe: strings.HasSuffix(keyword, ".exe")})
	}
	sort.Slice(targets, func(i, j int) bool {
		a, b := targets[i], targets[j]
		if a.exactExe != b.exactExe {
			return a.exactExe
		}
		if len(a.keyword) != len(b.keyword) {
			return len(a.keyword) > len(b.keyword)
		}
		return a.key < b.key
	})
	return targets
}

func matchesProcess(t target, lowerName string) bool {
	if lowerName == "" {
		return false
	}
	if t.exactExe {
		return lowerName == t.keyword
	}
	return strings.Contains(lowerName, t.keyword)
}

func processTarget(targets []target, name string) (string, bool) {
	name = strings.ToLower(name)
	for _, t := range targets {
		if matchesProcess(t, name) {
			return t.key, true
		}
	}
	return "", false
}

func titleTarget(targets []target, title string) (string, bool) {
	if title == "" {
		return "", false
	}
	title = strings.ToLower(title)
	for _, t := range targets {
		if !t.exactExe && strings.Contains(title, t.keyword) {
			return t.key, true
		}
	}
	return "", false
}

// A stable choice avoids repeated profile changes when several background
// processes match. Keep the currently selected target if it still runs.
func backgroundTarget(targets []target, processNames []string, previous string) (string, bool) {
	// Most configurations use exact .exe entries. Build the set once so
	// each of those lookups is O(1), without scanning the list repeatedly.
	names := make(map[string]struct{}, len(processNames))
	for _, name := range processNames {
		names[strings.ToLower(name)] = struct{}{}
	}
	matches := func(t target) bool {
		if t.exactExe {
			_, ok := names[t.keyword]
			return ok
		}
		for name := range names {
			if matchesProcess(t, name) {
				return true
			}
		}
		return false
	}
	for _, t := range targets {
		if t.key == previous && matches(t) {
			return t.key, true
		}
	}
	for _, t := range targets {
		if matches(t) {
			return t.key, true
		}
	}
	return "", false
}
