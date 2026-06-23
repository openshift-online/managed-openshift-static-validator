package internal

import "fmt"

// InvariantError indicates an expected property did not hold - should indicate a failure.
type InvariantError struct {
	Message string
}

func (e InvariantError) Error() string {
	return e.Message
}

// Verifier interface wraps running the checks to be performed. Every check should return
// a number of Results that can be printed.
type Verifier interface {
	Verify() []Result
}

// Severity represents the severity level of a verification result
type Severity int

const (
	SeverityOK Severity = iota
	SeverityInfo
	SeverityWarning
	SeverityCritical
)

func (s Severity) String() string {
	switch s {
	case SeverityOK:
		return "OK"
	case SeverityInfo:
		return "INFO"
	case SeverityWarning:
		return "WARNING"
	case SeverityCritical:
		return "CRITICAL"
	default:
		return "UNKNOWN"
	}
}

// Result lists all error conditions that can occur. These should be
// detailed enough to allow the user to fix the problem.
type Result struct {
	Message  string   `json:"message"`
	Severity Severity `json:"severity"`
}

// String returns a formatted string representation of the verification result
func (vr Result) String() string {
	switch vr.Severity {
	case SeverityOK:
		return fmt.Sprintf("OK - %s", vr.Message)
	case SeverityInfo:
		return fmt.Sprintf("I - %s", vr.Message)
	case SeverityWarning:
		return fmt.Sprintf("W - %s", vr.Message)
	case SeverityCritical:
		return fmt.Sprintf("E - %s", vr.Message)
	default:
		return fmt.Sprintf("? - %s", vr.Message)
	}
}
