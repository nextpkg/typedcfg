module example.org/env-demo

go 1.27.4

require (
	github.com/nextpkg/typedcfg v1.0.5
	github.com/pelletier/go-toml/v2 v2.4.3
	go.yaml.in/yaml/v3 v3.0.6
)

replace github.com/nextpkg/typedcfg => ../..
