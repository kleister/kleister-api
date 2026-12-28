package v1

import (
	"testing"

	"github.com/stretchr/testify/require"
)

func TestFromPtrIsNilSafe(t *testing.T) {
	value := "x"

	require.Equal(t, "x", FromPtr(&value))
	require.Equal(t, "", FromPtr[string](nil))
	require.Equal(t, 0, FromPtr[int](nil))
	require.False(t, FromPtr[bool](nil))
}
