package dotenv_test

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/westyxdev/nexus-cli/internal/dotenv"
)

func TestParse_CommentTravelsWithKey(t *testing.T) {
	input := "# database password\nDB_PASS=secret\n"
	entries, err := dotenv.Parse(strings.NewReader(input))
	require.NoError(t, err)
	require.Len(t, entries, 1)
	assert.Equal(t, "DB_PASS", entries[0].Key)
	assert.Equal(t, "secret", entries[0].Value)
	assert.Equal(t, "# database password", entries[0].Comment)
}

func TestParse_QuotedValues(t *testing.T) {
	input := `KEY="val with spaces"` + "\n"
	entries, err := dotenv.Parse(strings.NewReader(input))
	require.NoError(t, err)
	require.Len(t, entries, 1)
	assert.Equal(t, "val with spaces", entries[0].Value)
}

func TestParse_EmptyValue(t *testing.T) {
	input := "KEY=\n"
	entries, err := dotenv.Parse(strings.NewReader(input))
	require.NoError(t, err)
	require.Len(t, entries, 1)
	assert.Equal(t, "", entries[0].Value)
}

func TestParse_KeylessLine(t *testing.T) {
	input := "KEY\n"
	entries, err := dotenv.Parse(strings.NewReader(input))
	require.NoError(t, err)
	require.Len(t, entries, 1)
	assert.Equal(t, "KEY", entries[0].Key)
	assert.Equal(t, "", entries[0].Value)
}

func TestParse_MultiLineCommentAttachedToKey(t *testing.T) {
	input := "# line one\n# line two\nMY_KEY=val\n"
	entries, err := dotenv.Parse(strings.NewReader(input))
	require.NoError(t, err)
	require.Len(t, entries, 1)
	assert.Equal(t, "# line one\n# line two", entries[0].Comment)
}

func TestParse_BlankLineBreaksCommentAttachment(t *testing.T) {
	input := "# orphan comment\n\nMY_KEY=val\n"
	entries, err := dotenv.Parse(strings.NewReader(input))
	require.NoError(t, err)
	require.Len(t, entries, 1)
	assert.Equal(t, "", entries[0].Comment, "blank line must reset comment attachment")
}

func TestParse_NoCommentEmptyString(t *testing.T) {
	input := "MY_KEY=val\n"
	entries, err := dotenv.Parse(strings.NewReader(input))
	require.NoError(t, err)
	require.Len(t, entries, 1)
	assert.Equal(t, "", entries[0].Comment)
}

func TestParse_CommentLinesNotEntries(t *testing.T) {
	input := "# just a comment\nKEY=value\n"
	entries, err := dotenv.Parse(strings.NewReader(input))
	require.NoError(t, err)
	// comment line is not its own entry
	require.Len(t, entries, 1)
	assert.Equal(t, "KEY", entries[0].Key)
}
