package claude

import (
	"regexp"
	"strings"
)

// Claude Code records the slash commands run in its own prompt (/model, /goal,
// /compact, …) as ordinary user entries wrapped in tags, with their output in a
// second entry or a system one. None of it was written by the user as a
// message, so a transcript view must not show it as one.

var commandName = regexp.MustCompile(`(?s)<command-name>\s*(.*?)\s*</command-name>`)
var commandArgs = regexp.MustCompile(`(?s)<command-args>\s*(.*?)\s*</command-args>`)

// LocalCommand reads a "<command-name>" user entry: the command (with its
// leading slash) and its arguments. ok is false for any other entry.
func LocalCommand(raw Raw) (name, args string, ok bool) {
	if raw.Str("type") != "user" {
		return "", "", false
	}
	text := strings.TrimSpace(UserText(raw.Obj("message")))
	if !strings.HasPrefix(text, "<command-name>") {
		return "", "", false
	}
	m := commandName.FindStringSubmatch(text)
	if m == nil {
		return "", "", false
	}
	name = m[1]
	if a := commandArgs.FindStringSubmatch(text); a != nil {
		args = a[1]
	}
	return name, args, true
}

// IsLocalOutput reports whether raw is a local command's output or caveat: a
// system "local_command" entry, or a user entry that carries only the
// "<local-command-…>" wrappers.
func IsLocalOutput(raw Raw) bool {
	if raw.Str("type") == "system" {
		return raw.Str("subtype") == "local_command"
	}
	if raw.Str("type") != "user" {
		return false
	}
	return strings.HasPrefix(strings.TrimSpace(UserText(raw.Obj("message"))), "<local-command-")
}

// IsInjectedPrompt reports whether a user entry was put there by Claude Code
// rather than typed: a background task's notification (it carries an origin and
// a "system" prompt source) or the marker written when a request is interrupted.
func IsInjectedPrompt(raw Raw) bool {
	if raw.Str("type") != "user" {
		return false
	}
	if raw.Obj("origin").Str("kind") != "" || raw.Str("promptSource") == "system" {
		return true
	}
	return strings.HasPrefix(strings.TrimSpace(UserText(raw.Obj("message"))), "[Request interrupted by user")
}
