package resource

import (
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
)

// The temp-file error path is otherwise unreachable (the runner's workdir
// is writable, and the newer cover tools split the error return out of
// the covered call). The createTemp seam makes it specable: the error
// must surface to the caller, never a silent skip.
func TestInSurfacesCreateTempFailure(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte("payload"))
	}))
	defer srv.Close()

	orig := createTemp
	createTemp = func(dir, pattern string) (*os.File, error) {
		return nil, errors.New("temp boom")
	}
	defer func() { createTemp = orig }()

	req := GetRequest{
		Source:  Source{URL: srv.URL + "/feed.bin"},
		Version: Version{Kind: KindETag, Value: `"et-1"`},
	}
	_, err := In(req, t.TempDir(), new(strings.Builder))
	if err == nil {
		t.Fatal("expected the temp-file error to surface")
	}
}
