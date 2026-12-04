package v1

import "encoding/json"

func generationPrecondition(generation int64) patchOperation {
	var value any = generation
	if generation == 0 {
		value = json.RawMessage("null")
	}
	return patchOperation{Op: "test", Path: "/metadata/generation", Value: value}
}
