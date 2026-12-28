package api_test

import (
	"net/http"
	"net/http/httptest"
	"net/url"
	"testing"

	"github.com/bruli-lab/waterSystem-data-pipeline/internal/domain/forecast"
	apiinfra "github.com/bruli-lab/waterSystem-data-pipeline/internal/infra/api"
	"github.com/stretchr/testify/require"
)

func TestOpenMeteoReader_Read(t *testing.T) {
	t.Run(`Given an OpenMeteoReader struct,
	when Read method is called, then it requests the forecast of the configured coordinates`, func(t *testing.T) {
		var query url.Values
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			query = r.URL.Query()
			_, _ = w.Write([]byte(`{"hourly":{}}`))
		}))
		defer srv.Close()

		_, err := apiinfra.NewOpenMeteoReader(srv.URL, 10.25, -20.5).Read(t.Context(), forecast.Tomorrow())

		require.NoError(t, err)
		require.Equal(t, "10.25", query.Get("latitude"))
		require.Equal(t, "-20.5", query.Get("longitude"))
	})
}
