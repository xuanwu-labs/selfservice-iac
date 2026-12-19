// scrub.go: path scrubbing for client-bound messages. This is a
// transport-boundary concern: EVERY error crossing the API edge (the
// WrapInterceptor exit, plus callers that pre-scrub to log the raw text)
// runs through ScrubPaths so local filesystem layout (worktree dirs, tool
// paths like C:\work\...\terramate.exe) never reaches a client toast while
// stack context survives.
package errors

import (
	"regexp"
	"strings"
)

// ScrubPaths collapses Windows absolute paths in user-facing message text
// down to their final segment (keeps stack context, drops host filesystem
// layout like C:\work\...\terramate.exe). Two passes: (1) drive-prefixed paths
// (C:\Program Files\...\terraform.exe — spaces stop the match mid-path),
// then (2) the leftover backslash fragments (tools\terramate\terraform.exe).
var windowsPathRe = regexp.MustCompile(`[A-Za-z]:\\[^\s"]*`)

var backslashFragmentRe = regexp.MustCompile(`[^\s":\\]+(?:\\[^\s":\\]*)+`)

func ScrubPaths(s string) string {
	basename := func(m string) string {
		// Trailing separators/colons are common in error text ("E:\repo:"),
		// and a bare LastIndexAny would return the match unchanged.
		m = strings.TrimRight(m, `\/:`)
		i := strings.LastIndexAny(m, `\/:`)
		if i < 0 || i == len(m)-1 {
			return m
		}
		return m[i+1:]
	}
	s = windowsPathRe.ReplaceAllStringFunc(s, basename)
	return backslashFragmentRe.ReplaceAllStringFunc(s, basename)
}
