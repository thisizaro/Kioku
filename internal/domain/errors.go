// Package domain holds Kioku's entities and pure rules.
package domain

// KiokuError is a problem the caller can fix. Its text is shown to Claude and never logged,
// because it may quote the learner.
type KiokuError struct {
	Field   string
	Message string
}

func (e *KiokuError) Error() string {
	if e.Field == "" {
		return e.Message
	}
	return e.Field + ": " + e.Message
}
