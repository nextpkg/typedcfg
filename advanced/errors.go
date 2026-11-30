package advanced

import "github.com/nextpkg/typedcfg"

type ErrorType = typedcfg.ErrorType
type ConfigError = typedcfg.ConfigError

const (
	ErrorTypeUnknown           = typedcfg.ErrorTypeUnknown
	ErrorTypeParseFailure      = typedcfg.ErrorTypeParseFailure
	ErrorTypeValidationFailure = typedcfg.ErrorTypeValidationFailure
)

var NewConfigError = typedcfg.NewConfigError
var NewParseError = typedcfg.NewParseError
var NewValidationError = typedcfg.NewValidationError
