package composedproduct

import (
	"bytes"
	"context"
	"encoding/pem"
	"io"
	"log"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

const (
	goodRows   = `{"rows":[{"id":"a","value":"first"}]}`
	goodExport = `{"visitors":12}`
)

// answer serves one fixed JSON body.
func answer(body string) http.HandlerFunc {
	return func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(body))
	}
}

// compose runs the handler against two TLS producers and returns the caller's view and the log.
func compose(t *testing.T, rows, export http.HandlerFunc) (int, string, string) {
	t.Helper()
	mux := http.NewServeMux()
	mux.HandleFunc("/rows", rows)
	mux.HandleFunc("/export", export)
	server := httptest.NewUnstartedServer(mux)
	// The default logger is the one under test; the fake producer must not write to it.
	server.Config.ErrorLog = log.New(io.Discard, "", 0)
	server.StartTLS()
	t.Cleanup(server.Close)
	authority := filepath.Join(t.TempDir(), "ca.crt")
	public := pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: server.Certificate().Raw})
	if err := os.WriteFile(authority, public, 0o600); err != nil {
		t.Fatal(err)
	}
	producers, err := NewProducers(server.URL+"/rows", server.URL+"/export", authority)
	if err != nil {
		t.Fatal(err)
	}
	var output bytes.Buffer
	previous := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(&output, nil)))
	defer slog.SetDefault(previous)
	recorder := httptest.NewRecorder()
	request := httptest.NewRequestWithContext(t.Context(), http.MethodGet, summaryPath, nil)
	NewHandler(producers.Read).ServeHTTP(recorder, request)
	if strings.Contains(output.String(), server.URL) {
		t.Errorf("the log names a producer's address: %s", output.String())
	}
	return recorder.Code, recorder.Body.String(), output.String()
}

func TestPublishesBothInputsInOneAnswer(t *testing.T) {
	status, body, _ := compose(t, answer(goodRows), answer(goodExport))
	want := `{"rows":[{"id":"a","value":"first"}],"export":{"visitors":12}}` + "\n"
	if status != http.StatusOK || body != want {
		t.Fatalf("got %d %q", status, body)
	}
}

// TestNewFieldNeverReplacesPublishedOne covers names that differ only in case.
func TestNewFieldNeverReplacesPublishedOne(t *testing.T) {
	rows := `{"rows":[{"id":"a","value":"first","ID":"new"}],"Rows":[{"id":"b"}]}`
	status, body, _ := compose(t, answer(rows), answer(goodExport))
	want := `{"rows":[{"id":"a","value":"first"}],"export":{"visitors":12}}` + "\n"
	if status != http.StatusOK || body != want {
		t.Fatalf("got %d %q", status, body)
	}
}

// TestAnswerIsNotInflated keeps HTML characters as they are, so an answer stays near its inputs' size.
func TestAnswerIsNotInflated(t *testing.T) {
	status, body, _ := compose(t, answer(goodRows), answer(`"<&>"`))
	if status != http.StatusOK || !strings.Contains(body, `"export":"<&>"`) {
		t.Fatalf("got %d %q", status, body)
	}
}

// TestCompatibleProducerUpgradeKeepsWorking accepts added fields and drops them from the own contract.
func TestCompatibleProducerUpgradeKeepsWorking(t *testing.T) {
	status, body, _ := compose(t,
		answer(`{"rows":[{"id":"a","value":"first","unit":"m"}],"next":null}`), answer(goodExport))
	if status != http.StatusOK || strings.Contains(body, "unit") {
		t.Fatalf("got %d %q", status, body)
	}
}

func TestNeverPublishesPartialData(t *testing.T) {
	refuse := func(status int) http.HandlerFunc {
		return func(w http.ResponseWriter, _ *http.Request) { http.Error(w, "private detail", status) }
	}
	oversized := `"` + strings.Repeat("x", maxProducerBytes) + `"`
	for name, test := range map[string]struct {
		rows, export http.HandlerFunc
		input        string
	}{
		"rows down":              {refuse(http.StatusServiceUnavailable), answer(goodExport), "input=rows"},
		"export down":            {answer(goodRows), refuse(http.StatusServiceUnavailable), "input=export"},
		"rows field removed":     {answer(`{"rows":[{"id":"a"}]}`), answer(goodExport), "input=rows"},
		"rows field retyped":     {answer(`{"rows":[{"id":1,"value":"x"}]}`), answer(goodExport), "input=rows"},
		"rows field in capitals": {answer(`{"rows":[{"ID":"a","Value":"x"}]}`), answer(goodExport), "input=rows"},
		"rows list in capitals":  {answer(`{"Rows":[{"id":"a","value":"x"}]}`), answer(goodExport), "input=rows"},
		"rows entry empty":       {answer(`{"rows":[null]}`), answer(goodExport), "input=rows"},
		"rows text broken":       {answer(`{"rows":[{"id":"\ud800","value":"x"}]}`), answer(goodExport), "input=rows"},
		"export too deep":        {answer(goodRows), answer(strings.Repeat("[", 10000) + strings.Repeat("]", 10000)), "input=export"},
		"rows list removed":      {answer(`{"items":[]}`), answer(goodExport), "input=rows"},
		"export invalid":         {answer(goodRows), answer(`{"visitors":`), "input=export"},
		"export oversized":       {answer(goodRows), answer(oversized), "input=export"},
		"export is a page":       {answer(goodRows), refuse(http.StatusOK), "input=export"},
		"export moved":           {answer(goodRows), http.RedirectHandler("/rows", http.StatusFound).ServeHTTP, "input=export"},
		"export drops midway":    {answer(goodRows), func(http.ResponseWriter, *http.Request) { panic(http.ErrAbortHandler) }, "input=export"},
	} {
		t.Run(name, func(t *testing.T) {
			status, body, logged := compose(t, test.rows, test.export)
			if status != http.StatusServiceUnavailable || body != "a producer is unavailable\n" {
				t.Errorf("got %d %.100q", status, body)
			}
			if !strings.Contains(logged, test.input) || strings.Contains(logged, "private detail") {
				t.Errorf("log: %s", logged)
			}
		})
	}
}

// TestFailureCancelsTheOtherProducer does not keep a caller waiting for an answer it cannot use.
func TestFailureCancelsTheOtherProducer(t *testing.T) {
	started := time.Now()
	status, _, logged := compose(t, func(_ http.ResponseWriter, r *http.Request) {
		select {
		case <-r.Context().Done():
		case <-time.After(4 * time.Second):
		}
	}, answer(`{`))
	if status != http.StatusServiceUnavailable || time.Since(started) > 3*time.Second {
		t.Fatalf("got %d after %s", status, time.Since(started))
	}
	if !strings.Contains(logged, "input=export") {
		t.Fatalf("the cancelled input hides the failing one: %s", logged)
	}
}

func TestRequiresVerifiedHTTPS(t *testing.T) {
	server := httptest.NewTLSServer(answer(goodRows))
	defer server.Close()
	producers, err := NewProducers(server.URL, server.URL, "")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := producers.Read(t.Context()); err == nil {
		t.Fatal("an unknown certificate was accepted")
	}
	const good = "https://rows.products.svc/api/rows"
	withUser := url.URL{
		Scheme: "https",
		Host:   "rows.products.svc",
		Path:   "/",
		User:   url.UserPassword("user", "test-password"),
	}
	for _, bad := range []string{
		"", "http://rows.products.svc/", "https:///api", withUser.String(), good + "?a=b", good + "?", good + "#x",
	} {
		if _, err := NewProducers(good, bad, ""); err == nil {
			t.Errorf("%q was accepted", bad)
		}
		if _, err := NewProducers(bad, good, ""); err == nil {
			t.Errorf("%q was accepted for rows", bad)
		}
	}
	missing, err := NewProducers(good, good, filepath.Join(t.TempDir(), "absent"))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := missing.Read(t.Context()); err == nil || reason(err) != errTrust.Error() {
		t.Fatalf("missing CA certificate: %v", err)
	}
}

func TestRejectsWritesAndParameters(t *testing.T) {
	handler := NewHandler(func(context.Context) (*Composition, error) {
		t.Error("a rejected request reached the producers")
		return nil, errAnswer
	})
	for _, test := range []struct {
		method, target string
		status         int
	}{
		{http.MethodPost, summaryPath, http.StatusMethodNotAllowed},
		{http.MethodGet, summaryPath + "?producer=other", http.StatusBadRequest},
		{http.MethodGet, "/api/rows", http.StatusNotFound},
		{http.MethodGet, "/healthz", http.StatusOK},
		{http.MethodGet, "/openapi.json", http.StatusOK},
	} {
		recorder := httptest.NewRecorder()
		handler.ServeHTTP(
			recorder,
			httptest.NewRequestWithContext(t.Context(), test.method, test.target, nil),
		)
		if recorder.Code != test.status {
			t.Errorf("%s %s: %d", test.method, test.target, recorder.Code)
		}
	}
}
