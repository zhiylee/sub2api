package systemusage

import (
	"os"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestLoadUserIDs(t *testing.T) {
	t.Setenv(userIDsEnv, "")
	require.Empty(t, loadUserIDs())

	require.NoError(t, os.Unsetenv(userIDsEnv))
	require.Equal(t, []int64{1}, loadUserIDs())

	t.Setenv(userIDsEnv, " 42, 7 ")
	require.Equal(t, []int64{42, 7}, loadUserIDs())

	t.Setenv(userIDsEnv, "42, -7")
	require.Equal(t, []int64{1}, loadUserIDs())
}
