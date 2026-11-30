// Package resource implements file-resource, a read-only Concourse resource
// that watches a single URL-addressable file.
//
// The public API and wire formats are pinned by the spec suite in this
// directory; contract_test.go documents the full contract.
package resource

import "encoding/json"

// Kind values for Version.Kind.
const (
	KindETag = "etag"
	KindHash = "hash"
)

// Source is the resource's source configuration.
type Source struct {
	URL            string            `json:"url"`
	Strict         *bool             `json:"strict,omitempty"`
	SkipDownload   bool              `json:"skip_download,omitempty"`
	SkipTLSVerify  bool              `json:"skip_tls_verify,omitempty"`
	Headers        map[string]string `json:"headers,omitempty"`
	TimeoutSeconds int               `json:"timeout_seconds,omitempty"`

	// Credentials for ftp/ftps/sftp sources. Username and Password serve
	// FTP, FTPS, and SFTP password auth; the SFTP keys are SSH-specific and
	// ignored by http(s) sources.
	Username       string `json:"username,omitempty"`
	Password       string `json:"password,omitempty"`
	SFTPPrivateKey string `json:"sftp_private_key,omitempty"` // unencrypted PEM
	SFTPKnownHosts string `json:"sftp_known_hosts,omitempty"` // inline authorized_keys-format entries
}

// Version is a single resource version.
type Version struct {
	Kind  string `json:"kind"`
	Value string `json:"value"`
}

// CheckRequest is the stdin payload of the check command.
type CheckRequest struct {
	Source  Source   `json:"source"`
	Version *Version `json:"version,omitempty"`
}

// GetParams is the params block of the in (get) command.
type GetParams struct {
	Destination string `json:"destination,omitempty"`
	Filename    string `json:"filename,omitempty"`
}

// GetRequest is the stdin payload of the in (get) command.
type GetRequest struct {
	Source  Source    `json:"source"`
	Version Version   `json:"version"`
	Params  GetParams `json:"params,omitempty"`
}

// PutRequest is the stdin payload of the out (put) command.
type PutRequest struct {
	Source  Source          `json:"source"`
	Version *Version        `json:"version,omitempty"`
	Params  json.RawMessage `json:"params,omitempty"`
}

// MetadataField is one {name, value} pair of Concourse build metadata.
type MetadataField struct {
	Name  string `json:"name"`
	Value string `json:"value"`
}

// Response is the stdout payload of the in and out commands.
type Response struct {
	Version  Version         `json:"version"`
	Metadata []MetadataField `json:"metadata"`
}
