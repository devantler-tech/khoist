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
	"syscall"
	"time"
	"unicode/utf8"

	"github.com/devantler-tech/khoist/internal/jsoninput"
	strictjson "sigs.k8s.io/json"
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
		// Follow Secret rotation symlinks, but never wait for a pipe writer.
		file, err := os.OpenFile(p.authority, os.O_RDONLY|syscall.O_NONBLOCK, 0)
		if err != nil {
			return nil, errTrust
		}
		defer func() { _ = file.Close() }()
		info, err := file.Stat()
		if err != nil || !info.Mode().IsRegular() {
			return nil, errTrust
		}
		content, err := io.ReadAll(file)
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

// decodeRows accepts added fields but requires each published name exactly once.
// A later duplicate, even one written with escapes, must never replace a value.
func decodeRows(body []byte) ([]Row, error) {
	if !jsoninput.ValidUnicodeEscapes(body) {
		return nil, errContract
	}
	var answer struct {
		Rows []struct {
			ID    *string `json:"id"`
			Value *string `json:"value"`
		} `json:"rows"`
	}
	issues, err := strictjson.UnmarshalStrict(body, &answer, strictjson.DisallowDuplicateFields)
	if err != nil || len(issues) != 0 || answer.Rows == nil {
		return nil, errContract
	}
	rows := make([]Row, len(answer.Rows))
	for i, row := range answer.Rows {
		if row.ID == nil || row.Value == nil {
			return nil, errContract
		}
		rows[i] = Row{ID: *row.ID, Value: *row.Value}
	}
	return rows, nil
}
