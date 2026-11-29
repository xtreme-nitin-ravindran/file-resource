package resource

import (
	"encoding/json"
	"os"
	"strconv"
)

// decisionRecord is the decision record written to metadata.json: what was
// decided and why. It is both the metadata.json body (pointer fields
// marshalling to null) and the source of the stdout metadata pairs.
type decisionRecord struct {
	URL           string  `json:"url"`
	Kind          string  `json:"kind"`
	Value         string  `json:"value"`
	ETag          *string `json:"etag"`
	LastModified  *string `json:"last_modified"`
	ContentLength *int64  `json:"content_length"`
	Hash          *string `json:"hash"`
	Strict        bool    `json:"strict"`
	SkipDownload  bool    `json:"skip_download"`
	Reason        string  `json:"reason"`
}

// fields renders the record as Concourse metadata {name, value} pairs, in
// table order. Null record fields surface as empty strings.
func (r decisionRecord) fields() []MetadataField {
	ptr := func(p *string) string {
		if p == nil {
			return ""
		}
		return *p
	}
	length := ""
	if r.ContentLength != nil {
		length = strconv.FormatInt(*r.ContentLength, 10)
	}
	return []MetadataField{
		{Name: "url", Value: r.URL},
		{Name: "kind", Value: r.Kind},
		{Name: "value", Value: r.Value},
		{Name: "etag", Value: ptr(r.ETag)},
		{Name: "last_modified", Value: ptr(r.LastModified)},
		{Name: "content_length", Value: length},
		{Name: "hash", Value: ptr(r.Hash)},
		{Name: "strict", Value: strconv.FormatBool(r.Strict)},
		{Name: "skip_download", Value: strconv.FormatBool(r.SkipDownload)},
		{Name: "reason", Value: r.Reason},
	}
}

// writeMetadataJSON writes the decision record as UTF-8 JSON.
func writeMetadataJSON(file string, rec decisionRecord) error {
	// json.Marshal cannot fail for this input: every field is a string,
	// bool, or a pointer to a scalar.
	b, _ := json.Marshal(rec)
	return os.WriteFile(file, b, 0o644)
}
