package agentsession

import "regexp"

// sessionIDPattern is the shape a conversation id has in every store we read:
// a UUID in most, a short prefixed token in others. The id arrives from a
// file or database the agent CLI owns rather than from us, and it goes on to
// name a session and reach a command line, so one shaped like anything else
// is left where it was found.
var sessionIDPattern = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]{0,127}$`)

// ValidSessionID reports whether an id an agent reported has the shape a
// conversation id is allowed to take before it reaches a command line.
func ValidSessionID(id string) bool {
	return sessionIDPattern.MatchString(id)
}
