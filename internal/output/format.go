package output

import (
	"encoding/json"
	"fmt"
	"os"
	"strings"
	"text/tabwriter"
	"time"

	"golang.org/x/term"
)

// Format is the output format (table or json).
var Format string

// Table prints a formatted table to stdout.
func Table(headers []string, rows [][]string) {
	w := tabwriter.NewWriter(os.Stdout, 0, 0, 2, ' ', 0)

	// Header
	fmt.Fprintln(w, strings.Join(headers, "\t"))

	// Separator
	sep := make([]string, len(headers))
	for i, h := range headers {
		sep[i] = strings.Repeat("-", len(h))
	}
	fmt.Fprintln(w, strings.Join(sep, "\t"))

	// Rows
	for _, row := range rows {
		fmt.Fprintln(w, strings.Join(row, "\t"))
	}

	w.Flush()
}

// colorOn is false when stdout is piped, so scripts and agents get plain text.
var colorOn = term.IsTerminal(int(os.Stdout.Fd())) && os.Getenv("NO_COLOR") == ""

// Color wraps text in an ANSI color code when stdout is a terminal.
func Color(code, text string) string {
	if !colorOn {
		return text
	}
	return "\033[" + code + "m" + text + "\033[0m"
}

// StatusColor returns the status string, colored when stdout is a terminal.
func StatusColor(status string) string {
	switch status {
	case "active", "online":
		return Color("32", status) // green
	case "failed", "offline":
		return Color("31", status) // red
	case "deploying", "health_checking", "building", "cloning":
		return Color("33", status) // yellow
	case "pending", "queued", "superseded", "rolled_back", "cancelled":
		return Color("90", status) // dim
	default:
		return status
	}
}

func parseISOTime(iso string) (time.Time, bool) {
	for _, layout := range []string{
		time.RFC3339Nano,
		time.RFC3339,
		"2006-01-02T15:04:05",
		"2006-01-02T15:04:05.000000",
	} {
		if t, err := time.Parse(layout, iso); err == nil {
			return t, true
		}
	}
	return time.Time{}, false
}

// TimeSince parses an ISO timestamp and returns a human-readable relative time.
// Future timestamps (>= 1m ahead) render as "in <duration>" instead of "just now".
func TimeSince(iso string) string {
	if iso == "" {
		return "-"
	}

	t, ok := parseISOTime(iso)
	if !ok {
		return iso
	}

	d := time.Since(t)
	if d <= -time.Minute {
		until := -d
		switch {
		case until < time.Hour:
			return fmt.Sprintf("in %dm", int(until.Minutes()))
		case until < 24*time.Hour:
			return fmt.Sprintf("in %dh", int(until.Hours()))
		default:
			return fmt.Sprintf("in %dd", int(until.Hours()/24))
		}
	}

	switch {
	case d < time.Minute:
		return "just now"
	case d < time.Hour:
		return fmt.Sprintf("%dm ago", int(d.Minutes()))
	case d < 24*time.Hour:
		return fmt.Sprintf("%dh ago", int(d.Hours()))
	default:
		return fmt.Sprintf("%dd ago", int(d.Hours()/24))
	}
}

// TimeUntil parses an ISO expiration timestamp and returns a human-readable
// countdown (e.g. "in 15m", "in 2h", "in 7d", or "expired").
func TimeUntil(iso string) string {
	if iso == "" {
		return "-"
	}

	t, ok := parseISOTime(iso)
	if !ok {
		return iso
	}

	d := time.Until(t)
	switch {
	case d <= 0:
		return "expired"
	case d < time.Minute:
		return "in <1m"
	case d < time.Hour:
		return fmt.Sprintf("in %dm", int(d.Minutes()))
	case d < 24*time.Hour:
		return fmt.Sprintf("in %dh", int(d.Hours()))
	default:
		return fmt.Sprintf("in %dd", int(d.Hours()/24))
	}
}

// ShortID returns the first 8 characters of a UUID.
func ShortID(id string) string {
	if len(id) > 8 {
		return id[:8]
	}
	return id
}

// IsJSON returns true if the output format is JSON.
func IsJSON() bool {
	return Format == "json"
}

// JSON writes data as formatted JSON to stdout.
func JSON(data any) error {
	enc := json.NewEncoder(os.Stdout)
	enc.SetIndent("", "  ")
	return enc.Encode(data)
}
