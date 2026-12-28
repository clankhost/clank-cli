package api

import (
	"errors"
	"fmt"
)

// APIError represents a non-2xx response from the Clank API.
type APIError struct {
	StatusCode int
	Detail     string
	ErrorType  string
	Hint       string
}

func (e *APIError) Error() string {
	base := fmt.Sprintf("API error %d: %s", e.StatusCode, e.Detail)
	if e.Hint != "" {
		return fmt.Sprintf("%s\nHint: %s", base, e.Hint)
	}
	return base
}

func hintForAPIError(statusCode int, errorType string) string {
	switch errorType {
	case "plan_limit_exceeded", "quota_exceeded", "payment_required":
		return "Check your plan limits or upgrade your subscription in the Clank dashboard."
	case "disk_guard_blocked", "preflight_blocked":
		return "Run 'clank servers cleanup <server> --apply' to reclaim space, or pass --force to bypass the disk guard."
	}
	switch statusCode {
	case 402:
		return "Check your plan limits or upgrade your subscription in the Clank dashboard."
	case 403:
		return "Check your team role or API token permissions ('clank team current')."
	case 404:
		return "Verify the resource ID/slug and active team ('clank team current')."
	case 409:
		return "Wait for the in-progress operation to finish or cancel it first."
	case 412:
		return "A precondition was not met (e.g., server disk guard or agent version). Check the error detail above."
	case 429:
		return "Too many requests — wait a minute, then try again."
	case 502, 503, 504:
		return "The Clank API or gateway is temporarily unavailable — retry in a few seconds."
	default:
		return ""
	}
}

// IsNotFound returns true if the error is a 404.
func IsNotFound(err error) bool {
	var apiErr *APIError
	return errors.As(err, &apiErr) && apiErr.StatusCode == 404
}

// IsUnauthorized returns true if the error is a 401.
func IsUnauthorized(err error) bool {
	var apiErr *APIError
	return errors.As(err, &apiErr) && apiErr.StatusCode == 401
}

// IsConflict returns true if the error is a 409 (e.g., deployment in progress).
func IsConflict(err error) bool {
	var apiErr *APIError
	return errors.As(err, &apiErr) && apiErr.StatusCode == 409
}
