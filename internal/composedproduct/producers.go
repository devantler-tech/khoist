// Package composedproduct serves one data product built from the published APIs of two others.
package composedproduct

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"errors"
	"io"
	"mime"
	"net/http"
	"net/url"
	"os"
	"time"
	"unicode/utf8"

	"github.com/devantler-tech/khoist/internal/jsoninput"
)

const maxProducerBytes = 1 << 20

var (
	errAddress = errors.New(
		"both producers need an HTTPS address without credentials, query or fragment",
	)
	errTrust    = errors.New("the producers' CA certificate is unavailable")
	errAnswer   = errors.New("the producer did not answer with its published result")
	errContract = errors.New("the producer's answer does not match the supported contract")
)

// producerError names the failing input; the cause stays out of its message.
type producerError struct {
	input string
	cause error
}

func (e *producerError) Error() string { return "input " + e.input + " is unavailable" }
func (e *producerError) Unwrap() error { return e.cause }

// Row is one record of the rows product.
type Row struct {
	ID    string `json:"id"`
	Value string `json:"value"`
}

// Composition is complete by construction: no field is published without the other.
type Composition struct {
	Rows   []Row           `json:"rows"`
	Export json.RawMessage `json:"export"`
}

// Producers reads two fixed published outputs.
type Producers struct{ rows, export, authority string }

// NewProducers accepts only operator-supplied HTTPS addresses.
func NewProducers(rows, export, authority string) (*Producers, error) {
	if !publishedAddress(rows) || !publishedAddress(export) {
		return nil, errAddress
	}
	return &Producers{rows: rows, export: export, authority: authority}, nil
}

// publishedAddress accepts a plain HTTPS address that carries no credentials or parameters.
func publishedAddress(address string) bool {
	parsed, err := url.Parse(address)
	if err != nil || parsed.Scheme != "https" || parsed.Hostname() == "" || parsed.User != nil {
		return false
	}
	return parsed.RawQuery == "" && !parsed.ForceQuery && parsed.Fragment == ""
}

// Read returns both outputs, or the first failure after cancelling the other read.
func (p *Producers) Read(ctx context.Context) (*Composition, error) {
	client, err := p.client()
	if err != nil {
		return nil, err
	}
	defer client.CloseIdleConnections()
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	var result Composition
	failures := make(chan error, 2)
	go func() {
		body, err := fetch(ctx, client, p.rows)
		if err == nil {
			result.Rows, err = decodeRows(body)
		}
		failures <- named("rows", err)
	}()
	go func() {
		body, err := fetch(ctx, client, p.export)
		result.Export = body
		failures <- named("export", err)
	}()
	var first error
	for range 2 {
		if err := <-failures; err != nil && first == nil {
			first = err
			cancel()
		}
	}
	if first != nil {
		return nil, first
	}
	return &result, nil
}

func named(input string, err error) error {
	if err == nil {
		return nil
	}
	return &producerError{input: input, cause: err}
}

// client verifies the producers and follows neither redirects nor proxies. Building it per read
// picks up a renewed CA certificate without a restart.
func (p *Producers) client() (*http.Client, error) {
	var roots *x509.CertPool
	if p.authority != "" {
		content, err := os.ReadFile(p.authority)
		if err != nil {
			return nil, errTrust
		}
		roots = x509.NewCertPool()
		if !roots.AppendCertsFromPEM(content) {
			return nil, errTrust
		}
	}
	return &http.Client{
		Transport: &http.Transport{
			TLSClientConfig:        &tls.Config{MinVersion: tls.VersionTLS12, RootCAs: roots},
			TLSHandshakeTimeout:    3 * time.Second,
			MaxResponseHeaderBytes: 16 << 10,
			DisableCompression:     true,
		},
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}, nil
}

// fetch reads one complete, bounded JSON answer.
func fetch(ctx context.Context, client *http.Client, address string) ([]byte, error) {
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, address, nil)
	if err != nil {
		return nil, errAddress
	}
	request.Header.Set("Accept", "application/json")
	// #nosec G704 -- The address comes from the operator's configuration, never from a caller.
	response, err := client.Do(request)
	if err != nil {
		return nil, err
	}
	defer func() { _ = response.Body.Close() }()
	types := response.Header.Values("Content-Type")
	if response.StatusCode != http.StatusOK || len(types) != 1 ||
		len(response.Header.Values("Content-Range")) != 0 ||
		len(response.Header.Values("Content-Encoding")) != 0 {
		return nil, errAnswer
	}
	contentType, _, err := mime.ParseMediaType(types[0])
	if err != nil || contentType != "application/json" {
		return nil, errAnswer
	}
	body, err := io.ReadAll(io.LimitReader(response.Body, maxProducerBytes+1))
	if err != nil {
		return nil, err
	}
	if len(body) > maxProducerBytes || !utf8.Valid(body) || !json.Valid(body) {
		return nil, errAnswer
	}
	return body, nil
}

// UnmarshalJSON requires the exact published field names. The default decoding ignores case, so a
// new field named "ID" would silently replace "id".
func (r *Row) UnmarshalJSON(body []byte) error {
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(body, &fields); err != nil {
		return errContract
	}
	var id, value *string
	if json.Unmarshal(fields["id"], &id) != nil || json.Unmarshal(fields["value"], &value) != nil ||
		id == nil || value == nil {
		return errContract
	}
	r.ID, r.Value = *id, *value
	return nil
}

// decodeRows accepts added fields, a compatible change, and rejects missing or renamed ones.
func decodeRows(body []byte) ([]Row, error) {
	var answer map[string]json.RawMessage
	if !jsoninput.ValidUnicodeEscapes(body) || json.Unmarshal(body, &answer) != nil {
		return nil, errContract
	}
	var published []*Row
	if json.Unmarshal(answer["rows"], &published) != nil || published == nil {
		return nil, errContract
	}
	rows := make([]Row, 0, len(published))
	for _, row := range published {
		if row == nil {
			return nil, errContract
		}
		rows = append(rows, *row)
	}
	return rows, nil
}
