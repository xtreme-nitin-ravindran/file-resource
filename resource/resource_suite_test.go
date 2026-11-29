package resource_test

import (
	"io"
	"testing"

	"github.com/onsi/ginkgo/v2"
	"github.com/onsi/gomega"

	"github.com/xtreme-nitin-ravindran/file-resource/resource"
)

// TestResources runs the Ginkgo spec suite for file-resource.
//
// Run everything:        go test ./resource
// Focus one area:        go test ./resource -ginkgo.focus 'non-strict'
// Verbose + steps:       go test ./resource -ginkgo.v
func TestResources(t *testing.T) {
	gomega.RegisterFailHandler(ginkgo.Fail)
	ginkgo.RunSpecs(t, "file-resource")
}

// The exact function signatures the spec suite compiles against (see the
// contract documentation in contract_test.go).
var (
	_ func(resource.CheckRequest, io.Writer) ([]resource.Version, error)      = resource.Check
	_ func(resource.GetRequest, string, io.Writer) (resource.Response, error) = resource.In
	_ func(resource.PutRequest, io.Writer) (resource.Response, error)         = resource.Out
)
