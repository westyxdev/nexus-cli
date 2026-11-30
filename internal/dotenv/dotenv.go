// Package dotenv parses .env files into a list of key-value entries with comments.
package dotenv

import (
	"bufio"
	"io"
	"strings"
)

// Entry is a single key-value pair from a .env file.
// Comment holds the contiguous block of #-prefixed lines immediately preceding
// the entry in the source file - empty string if no comment precedes the entry.
type Entry struct {
	Key     string
	Value   string
	Comment string
}

// Parse reads a .env file from r and returns the list of entries in source order.
func Parse(r io.Reader) ([]Entry, error) {
	var entries []Entry
	var pendingComment []string

	scanner := bufio.NewScanner(r)
	for scanner.Scan() {
		line := scanner.Text()

		// Blank line resets comment accumulator.
		if strings.TrimSpace(line) == "" {
			pendingComment = pendingComment[:0]
			continue
		}

		// Comment line - accumulate, do not emit an entry.
		if strings.HasPrefix(strings.TrimSpace(line), "#") {
			pendingComment = append(pendingComment, strings.TrimSpace(line))
			continue
		}

		// Key-value line.
		comment := strings.Join(pendingComment, "\n")
		pendingComment = pendingComment[:0]

		key, value := parseLine(line)
		entries = append(entries, Entry{Key: key, Value: value, Comment: comment})
	}
	return entries, scanner.Err()
}

func parseLine(line string) (key, value string) {
	idx := strings.IndexByte(line, '=')
	if idx == -1 {
		// Keyless line - no = sign.
		return strings.TrimSpace(line), ""
	}
	key = strings.TrimSpace(line[:idx])
	raw := line[idx+1:]

	// Strip surrounding quotes if present.
	raw = strings.TrimSpace(raw)
	if len(raw) >= 2 && raw[0] == '"' && raw[len(raw)-1] == '"' {
		raw = raw[1 : len(raw)-1]
	}
	return key, raw
}
