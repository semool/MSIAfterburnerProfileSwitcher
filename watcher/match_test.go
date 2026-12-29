package watcher

import "testing"

func TestExecutableTargets(t *testing.T) {
	targets := makeTargets(map[string]string{"Cyberpunk2077.EXE": "-Profile4", "RDR2.exe": ""})
	for _, tc := range []struct {
		name string
		want string
	}{
		{"CYBERPUNK2077.exe", "Cyberpunk2077.EXE"},
		{"rdr2.EXE", "RDR2.exe"},
		{"HxD.exe", ""},
		{"Cyberpunk2077.exe.bak", ""},
		{"myCyberpunk2077.exe", ""},
		{"Cyberpunk2077", ""},
	} {
		got, ok := processTarget(targets, tc.name)
		if got != tc.want || ok != (tc.want != "") {
			t.Errorf("process %q: got %q/%t, want %q", tc.name, got, ok, tc.want)
		}
	}
	for _, title := range []string{"Cyberpunk2077.exe - HxD", "C:\\Games\\RDR2.exe - Explorer", "RDR2.exe", "cyberpunk2077.EXE"} {
		if got, ok := titleTarget(targets, title); ok {
			t.Errorf("unexpected title match %q -> %s", title, got)
		}
	}
}

func TestLegacyAndPriority(t *testing.T) {
	targets := makeTargets(map[string]string{"mygame": "", "mygame.exe": "-Profile4", "Game Window": "", "": "", " ": ""})
	if got, _ := processTarget(targets, "MyGame.exe"); got != "mygame.exe" {
		t.Fatalf("exact name must take priority, got %q", got)
	}
	if got, _ := processTarget(targets, "MyGame2.exe"); got != "mygame" {
		t.Fatalf("legacy process match missing, got %q", got)
	}
	if got, _ := titleTarget(targets, "GAME WINDOW - example"); got != "Game Window" {
		t.Fatalf("legacy title match missing, got %q", got)
	}
	if _, ok := processTarget(targets, "irrelevant.exe"); ok {
		t.Fatal("empty keys must not match")
	}
}

func TestStableBackground(t *testing.T) {
	targets := makeTargets(map[string]string{"a.exe": "-Profile2", "b.exe": "-Profile3"})
	for i := 0; i < 50; i++ {
		if got, _ := backgroundTarget(targets, []string{"B.EXE", "a.exe"}, ""); got != "a.exe" {
			t.Fatalf("unstable priority: %q", got)
		}
		if got, _ := backgroundTarget(targets, []string{"a.exe", "b.exe"}, "b.exe"); got != "b.exe" {
			t.Fatalf("did not retain existing target: %q", got)
		}
	}
	if got, _ := backgroundTarget(targets, []string{"a.exe"}, "b.exe"); got != "a.exe" {
		t.Fatalf("did not handle closed process: %q", got)
	}
	if _, ok := backgroundTarget(targets, []string{"hxd.exe"}, "b.exe"); ok {
		t.Fatal("unexpected process match")
	}
}
