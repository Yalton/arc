// Package gittest keeps git quiet in tests. Import it for its side effect
// from one test file of every package whose tests create commits:
//
//	import _ "github.com/Yalton/arc/internal/gitx/gittest"
package gittest

import "os"

// Every 'git commit' starts a detached 'git maintenance run --auto', which
// writes .git/objects/maintenance.lock after the commit has returned. A
// t.TempDir cleanup running at that moment fails with "unlinkat
// .git/objects: directory not empty" (arc-4mc). The settings travel in the
// environment so that every git process a test starts inherits them.
func init() {
	for k, v := range map[string]string{
		"GIT_CONFIG_COUNT": "2",
		"GIT_CONFIG_KEY_0": "maintenance.auto", "GIT_CONFIG_VALUE_0": "false",
		"GIT_CONFIG_KEY_1": "gc.auto", "GIT_CONFIG_VALUE_1": "0",
	} {
		_ = os.Setenv(k, v)
	}
}
