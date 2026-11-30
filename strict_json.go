package typedcfg

import (
	"encoding/json"
	"encoding/json/jsontext"
	jsonv2 "encoding/json/v2"
)

// WithStrictJSON selects the JSON codec and rejects duplicate object keys,
// unknown struct fields, and trailing tokens. Struct names and value rules
// otherwise follow encoding/json.
func WithStrictJSON() Option {
	return WithCodec(decodeStrictJSON, json.Marshal)
}

func decodeStrictJSON(data []byte, dst any) error {
	return jsonv2.Unmarshal(data, dst,
		json.DefaultOptionsV1(),
		jsontext.AllowDuplicateNames(false),
		jsonv2.RejectUnknownMembers(true),
	)
}
