package output

import (
	"encoding/json"
	"fmt"
	"io"
	"strings"
	"text/tabwriter"

	"github.com/westyxdev/nexus-cli/internal/api"
	"github.com/westyxdev/nexus-cli/internal/clierror"
)

// Mask is the redacted placeholder shown for secret values in table output.
const Mask = "***"

// PrintValue renders a single resource value (the get verb). table is a
// one-row KEY/VALUE view (value masked when masked is true); plain is the bare
// value with a trailing newline (no quoting or prefix, for scripting); json is
// the single resource object, including its environment.
func PrintValue(w io.Writer, format string, r api.Resource, masked bool) error {
	switch format {
	case "table":
		tw := tabwriter.NewWriter(w, 0, 0, 2, ' ', 0)
		fmt.Fprintln(tw, "KEY\tVALUE")
		value := r.Value
		switch {
		case r.NotSet:
			value = NotSet
		case masked:
			value = Mask
		}
		fmt.Fprintf(tw, "%s\t%s\n", r.Key, value)
		return tw.Flush()
	case "json":
		return json.NewEncoder(w).Encode(r)
	case "plain":
		fmt.Fprintln(w, r.Value)
		return nil
	default:
		return clierror.ErrUsage(fmt.Sprintf("unknown format %q: must be table, json, or plain", format))
	}
}

// Row is implemented by each displayable view type.
type Row interface {
	RowID() string
	Cells(active bool) []string
	Plain() string
}

// Print renders items in the given format to w. header is the tab-separated
// column header string (e.g. "ID\tNAME\tROLE\tACTIVE").
func Print[T Row](w io.Writer, header string, items []T, format, activeID string) error {
	switch format {
	case "table":
		tw := tabwriter.NewWriter(w, 0, 0, 2, ' ', 0)
		fmt.Fprintln(tw, header)
		for _, item := range items {
			fmt.Fprintln(tw, strings.Join(item.Cells(item.RowID() == activeID), "\t"))
		}
		return tw.Flush()
	case "json":
		return json.NewEncoder(w).Encode(items)
	case "plain":
		for _, item := range items {
			fmt.Fprintln(w, item.Plain())
		}
		return nil
	default:
		return clierror.ErrUsage(fmt.Sprintf("unknown format %q: must be table, json, or plain", format))
	}
}
