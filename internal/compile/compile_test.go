package compile_test

import (
	"testing"

	"github.com/dalcyhq/dalcy/internal/compile"
	"github.com/stretchr/testify/require"
)

// At 44100 Hz and 24 fps a frame holds 1837.5 samples. Pieces measured between absolute positions add up.
func TestSampleAt(t *testing.T) {
	require.EqualValues(t, 0, compile.SampleAt(0, 24, 44100))
	require.EqualValues(t, 1838, compile.SampleAt(1, 24, 44100))
	require.EqualValues(t, 3675, compile.SampleAt(2, 24, 44100))
	require.EqualValues(t, 44100, compile.SampleAt(24, 24, 44100))
}
