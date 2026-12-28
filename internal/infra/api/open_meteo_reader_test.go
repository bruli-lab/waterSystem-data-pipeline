//go:build infra

package api_test

import (
	"testing"

	"github.com/bruli-lab/waterSystem-data-pipeline/internal/domain/forecast"
	apiinfra "github.com/bruli-lab/waterSystem-data-pipeline/internal/infra/api"
	"github.com/stretchr/testify/require"
)

func TestOpenMeteoReader(t *testing.T) {
	read := apiinfra.NewOpenMeteoReader(apiinfra.OpenMeteoAPI, 41.4, 2.2)
	slot := forecast.Tomorrow()
	weath, err := read.Read(t.Context(), slot)
	require.NoError(t, err)
	require.Len(t, weath, 24)
}
