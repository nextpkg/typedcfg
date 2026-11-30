package cliv3_test

import (
	"context"
	"testing"

	"github.com/knadh/koanf/parsers/json"
	"github.com/knadh/koanf/providers/rawbytes"
	"github.com/knadh/koanf/v2"
	"github.com/nextpkg/typedcfg/advanced/adapters/cliv3"
	"github.com/stretchr/testify/require"
	"github.com/urfave/cli/v3"
)

func TestFlagsOverrideOnlyWhenSet(t *testing.T) {
	for _, tc := range []struct {
		name    string
		args    []string
		port    int
		enabled bool
	}{
		{"unset", []string{"app", "serve"}, 9000, true},
		{"root alias and nested false", []string{"app", "-p", "9090", "serve", "--enabled=false"}, 9090, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			type Config struct {
				Server struct {
					Port int `json:"port"`
				} `json:"server"`
				Enabled bool `json:"enabled"`
			}
			cmd := &cli.Command{
				Name:  "app",
				Flags: []cli.Flag{&cli.IntFlag{Name: "server.port", Aliases: []string{"p"}, Value: 8080}},
				Commands: []*cli.Command{{
					Name:  "serve",
					Flags: []cli.Flag{&cli.BoolFlag{Name: "enabled"}},
					Action: func(ctx context.Context, cmd *cli.Command) error {
						k := koanf.New(".")
						if err := k.Load(rawbytes.Provider([]byte(`{"server":{"port":9000},"enabled":true}`)), json.Parser()); err != nil {
							return err
						}
						if err := k.Load(cliv3.Provider(cmd, "server.port", "enabled"), nil); err != nil {
							return err
						}
						var cfg Config
						if err := k.UnmarshalWithConf("", &cfg, koanf.UnmarshalConf{Tag: "json"}); err != nil {
							return err
						}
						require.Equal(t, tc.port, cfg.Server.Port)
						require.Equal(t, tc.enabled, cfg.Enabled)
						return nil
					},
				}},
			}
			require.NoError(t, cmd.Run(t.Context(), tc.args))
		})
	}
}

func TestFlagsErrors(t *testing.T) {
	_, err := cliv3.Provider(nil, "port").Read()
	require.ErrorContains(t, err, "nil")

	cmd := &cli.Command{Name: "app"}
	for _, bad := range []string{"", ".port", "port.", "server..port"} {
		_, err := cliv3.Provider(cmd, bad).Read()
		require.ErrorContains(t, err, "invalid configuration flag name")
	}

	_, err = cliv3.Provider(cmd, "port").ReadBytes()
	require.ErrorContains(t, err, "nil parser")
}
