module example.org/cli-demo

go 1.27.4

require (
	github.com/nextpkg/typedcfg/advanced v1.0.1
	github.com/nextpkg/typedcfg/advanced/adapters/cliv3 v0.0.0
	github.com/urfave/cli/v3 v3.14.0
)

require (
	github.com/fsnotify/fsnotify v1.10.1 // indirect
	github.com/gabriel-vasile/mimetype v1.4.16 // indirect
	github.com/go-playground/locales v0.14.2 // indirect
	github.com/go-playground/universal-translator v0.18.2 // indirect
	github.com/go-playground/validator/v10 v10.30.6 // indirect
	github.com/go-viper/mapstructure/v2 v2.5.0 // indirect
	github.com/knadh/koanf/maps v0.1.3 // indirect
	github.com/knadh/koanf/parsers/json v1.0.1 // indirect
	github.com/knadh/koanf/parsers/yaml v1.1.1 // indirect
	github.com/knadh/koanf/providers/env v1.1.0 // indirect
	github.com/knadh/koanf/providers/file v1.2.1 // indirect
	github.com/knadh/koanf/v2 v2.4.1 // indirect
	github.com/leodido/go-urn v1.5.0 // indirect
	github.com/mitchellh/copystructure v1.2.0 // indirect
	github.com/mitchellh/reflectwalk v1.0.2 // indirect
	github.com/nextpkg/typedcfg v1.1.0 // indirect
	github.com/nextpkg/typedcfg/validator v1.0.1 // indirect
	go.yaml.in/yaml/v3 v3.0.6 // indirect
	golang.org/x/crypto v0.59.0 // indirect
	golang.org/x/sys v0.50.0 // indirect
	golang.org/x/text v0.44.0 // indirect
)

replace (
	github.com/nextpkg/typedcfg => ../../..
	github.com/nextpkg/typedcfg/advanced => ../..
	github.com/nextpkg/typedcfg/advanced/adapters/cliv3 => ../../adapters/cliv3
)
