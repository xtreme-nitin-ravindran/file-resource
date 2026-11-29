package resource

import "io"

// Out implements the out (put) command: a read-only no-op that echoes the
// input version and never touches the network.
func Out(req PutRequest, stderr io.Writer) (Response, error) {
	if err := validateSource(req.Source); err != nil {
		return Response{}, err
	}
	warnCosts(req.Source, stderr)

	rec := decisionRecord{
		URL:          req.Source.URL,
		Strict:       effectiveStrict(req.Source),
		SkipDownload: req.Source.SkipDownload,
	}

	if req.Version == nil {
		rec.Reason = "no version supplied"
		return Response{Version: Version{Kind: "", Value: ""}, Metadata: rec.fields()}, nil
	}

	rec.Kind = req.Version.Kind
	rec.Value = req.Version.Value
	rec.Reason = "no-op"
	return Response{Version: *req.Version, Metadata: rec.fields()}, nil
}
