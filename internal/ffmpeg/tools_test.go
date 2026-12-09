package ffmpeg_test

import (
	"testing"

	"github.com/dalcyhq/dalcy/internal/ffmpeg"
	"github.com/stretchr/testify/require"
)

func TestParseVersion(t *testing.T) {
	_, major, minor, err := ffmpeg.ParseVersion([]byte("ffmpeg version n9.1-15-gf808c539ae-20261208 Copyright\n"))
	require.NoError(t, err)
	require.Equal(t, []int{9, 1}, []int{major, minor})

	_, _, _, err = ffmpeg.ParseVersion([]byte("ffmpeg version N-12345-gabcdef Copyright\n"))
	require.Error(t, err)
}
