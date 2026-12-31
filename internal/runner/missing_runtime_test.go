package runner

import "testing"

func TestMissingRuntimeReadsOnlyLauncherMessages(t *testing.T) {
	const absent = "Node is missing from PATH. " + nodeRepair
	for _, tc := range []struct {
		exit         int
		stderr, want string
	}{
		{127, "env: node: No such file or directory\n", absent},
		{127, "/usr/bin/env: ‘node’: No such file or directory\n", absent},
		{127, "env: can't execute 'node': No such file or directory\n", absent},
		{127, "/usr/bin/env: „node“: Datei oder Verzeichnis nicht gefunden\n", absent},
		{1, "\x1b[31mYou are running Node.js 18.20.4.\x1b[0m\nPlaywright requires Node.js 20 or higher. \nPlease update your version of Node.js.\n", "Node 18.20.4 is too old for the installed Playwright. " + nodeRepair},
		{1, "env: node: No such file or directory\n", ""},
		{127, "sh: vite: command not found\n", ""},
		{127, "globalSetup failed\nenv: node: No such file or directory\n", ""},
		{1, "You are running Node.js 18.20.4.\n", ""},
		{1, "", ""},
	} {
		if got := missingRuntime(tc.exit, []byte(tc.stderr)); got != tc.want {
			t.Errorf("exit %d, %q: %q", tc.exit, tc.stderr, got)
		}
	}
}
