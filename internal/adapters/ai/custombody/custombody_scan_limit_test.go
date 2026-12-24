package custombody

import (
	"testing"

	"github.com/stretchr/testify/require"
)

func TestScanCompletionJSON_Limit(t *testing.T) {
	require.NoError(t, ScanCompletionJSON([]byte(`{"a":"x"}`), "", true))
	require.NoError(t, ScanCompletionJSON([]byte(`{"a":"x"}`), "sk-test", false))

	many := make([]byte, 0, 100000)
	many = append(many, '[')
	for i := 0; i < 32770; i++ {
		if i > 0 {
			many = append(many, ',')
		}
		many = append(many, '1')
	}
	many = append(many, ']')
	require.ErrorIs(t, ScanCompletionJSON(many, "", true), ErrInvalidResponse)
	require.ErrorIs(t, ScanCompletionJSON(many, "", false), ErrInvalidResponse)

	exact := []byte{'['}
	for i := 0; i < 32766; i++ {
		if i > 0 {
			exact = append(exact, ',')
		}
		exact = append(exact, '1')
	}
	exact = append(exact, ']')
	require.NoError(t, ScanCompletionJSON(exact, "", false))
	require.NoError(t, ScanCompletionJSON(exact, "", true))

	over := []byte{'['}
	for i := 0; i < 32767; i++ {
		if i > 0 {
			over = append(over, ',')
		}
		over = append(over, '1')
	}
	over = append(over, ']')
	require.ErrorIs(t, ScanCompletionJSON(over, "", true), ErrInvalidResponse)
	require.ErrorIs(t, ScanCompletionJSON(over, "", false), ErrInvalidResponse)

	// Wrappers without cap keep scanning large bodies.
	require.NoError(t, ScanJSON(many, ""))
	require.NoError(t, ScanLegacyJSON(many, ""))

	dup := []byte(`{"a":1,"a":2}`)
	require.NoError(t, ScanCompletionJSON(dup, "", false))
	require.ErrorIs(t, ScanCompletionJSON(dup, "sk-test", false), ErrInvalidResponse)
	require.ErrorIs(t, ScanCompletionJSON(dup, "", true), ErrInvalidResponse)
	require.ErrorIs(t, ScanJSON(dup, ""), ErrInvalidResponse)
	require.ErrorIs(t, ScanJSON(dup, "sk-test"), ErrInvalidResponse)
	require.ErrorIs(t, ScanLegacyJSON(dup, ""), ErrInvalidResponse)
	require.ErrorIs(t, ScanLegacyJSON(dup, "sk-test"), ErrInvalidResponse)
	require.NoError(t, ScanLegacyJSON([]byte(`{"model":"a","MODEL":"b"}`), "sk-test"))
}
