package configure_test

import (
	"os"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/khambek-archakov/jitLog/internal/configure"
)

func TestAJPCountries(t *testing.T) {
	t.Setenv("AJP_COUNTRIES", " RU, ,AE:Abu Dhabi ")
	assert.Equal(t, []string{"RU", "AE:Abu Dhabi"}, configure.AJPCountries())

	t.Setenv("AJP_COUNTRIES", "")
	assert.Equal(t, []string{}, configure.AJPCountries(), "set but empty: import nothing")

	require.NoError(t, os.Unsetenv("AJP_COUNTRIES"))
	assert.Equal(
		t, []string{"RU", "BY", "AZ", "AM", "KZ", "TR:Istanbul", "AE:Dubai", "AE:Abu Dhabi"}, configure.AJPCountries(),
	)
}
