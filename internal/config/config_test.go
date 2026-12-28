package config_test

import (
	"testing"

	"github.com/bruli-lab/waterSystem-data-pipeline/internal/config"
	"github.com/stretchr/testify/require"
)

func TestNew(t *testing.T) {
	tests := []struct {
		name      string
		latitude  string
		longitude string
		wantErr   bool
	}{
		{
			name:      "with valid coordinates, then it returns them",
			latitude:  "10.25",
			longitude: "-20.5",
		},
		{
			name:      "with an empty latitude, then it returns an error",
			longitude: "-20.5",
			wantErr:   true,
		},
		{
			name:     "with an empty longitude, then it returns an error",
			latitude: "10.25",
			wantErr:  true,
		},
		{
			name:      "with a latitude that is not a number, then it returns an error",
			latitude:  "north",
			longitude: "-20.5",
			wantErr:   true,
		},
	}
	for _, tt := range tests {
		t.Run(`Given the environment variables,
		when New function is called `+tt.name, func(t *testing.T) {
			for _, name := range []string{
				"SERVER_HOST", "NATS_SERVER_URL", "INFLUXDB_URL", "INFLUXDB_TOKEN", "INFLUXDB_ORG", "INFLUXDB_BUCKET", "LOG_LEVEL",
			} {
				t.Setenv(name, "value")
			}
			t.Setenv("OPEN_METEO_LATITUDE", tt.latitude)
			t.Setenv("OPEN_METEO_LONGITUDE", tt.longitude)

			got, err := config.New()

			if tt.wantErr {
				require.Error(t, err)
				return
			}
			require.NoError(t, err)
			require.InDelta(t, 10.25, got.OpenMeteoLatitude, 0)
			require.InDelta(t, -20.5, got.OpenMeteoLongitude, 0)
		})
	}
}
