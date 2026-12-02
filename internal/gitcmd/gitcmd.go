// Package gitcmd builds the Git invocations used to inspect a repository
// whose configuration and contents are not trusted.
package gitcmd

import (
	"os"
	"os/exec"
)

// Command returns a git command for dir that reads the repository without
// running programs it configures and without contacting its remotes:
// no filesystem monitor or hook, no bare repository adopted from inside
// the tree, no lazy fetch of missing objects, no credential prompt and no
// opportunistic index refresh.
func Command(dir string, args ...string) *exec.Cmd {
	command := exec.Command("git", append([]string{
		"-c", "core.fsmonitor=false",
		"-c", "core.hooksPath=" + os.DevNull,
		"-c", "safe.bareRepository=explicit",
	}, args...)...)
	command.Dir = dir
	command.Env = append(os.Environ(),
		"GIT_NO_LAZY_FETCH=1",
		// Git before 2.45 ignores GIT_NO_LAZY_FETCH; an empty protocol
		// allow-list stops every transport there as well.
		"GIT_ALLOW_PROTOCOL=",
		"GIT_TERMINAL_PROMPT=0",
		"GIT_OPTIONAL_LOCKS=0",
	)
	return command
}
