package database

import (
	"bytes"
	"encoding/json"
	"unicode/utf8"
)

// Struct decoding accepts case aliases and ignores unknown fields. Check the
// closed decision objects separately from evidence, whose keys are inventory data.
func decodeAssetReview(data []byte, dest any, decisions ...string) bool {
	if !utf8.Valid(data) {
		return false
	}
	var envelope map[string]json.RawMessage
	fields := append([]string{"snapshot", "evidence", "reviewer", "reason"}, decisions...)
	if json.Unmarshal(data, &envelope) != nil || !exactAssetReviewFields(envelope, fields...) {
		return false
	}
	// Walk the original, syntax-checked input before trusting any mapped value.
	d := json.NewDecoder(bytes.NewReader(data))
	d.UseNumber()
	if checkWorkflowReviewKeys(d, false) != nil {
		return false
	}
	if raw, ok := envelope["resolutions"]; ok {
		var resolutions []map[string]json.RawMessage
		if json.Unmarshal(raw, &resolutions) != nil {
			return false
		}
		for _, resolution := range resolutions {
			if !exactAssetReviewFields(resolution, "id", "number", "ownership_class") {
				return false
			}
		}
	}
	return json.Unmarshal(data, dest) == nil
}

func exactAssetReviewFields(object map[string]json.RawMessage, fields ...string) bool {
	if len(object) != len(fields) {
		return false
	}
	for _, field := range fields {
		if value, ok := object[field]; !ok || bytes.Equal(value, []byte("null")) {
			return false
		}
	}
	return true
}
