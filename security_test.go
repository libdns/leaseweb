package leaseweb

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/libdns/libdns"
)

func response(status int, body string) *http.Response {
	return &http.Response{StatusCode: status, Header: http.Header{"Content-Type": {"application/json"}}, Body: io.NopCloser(strings.NewReader(body))}
}

func TestRedirectsNeverForwardCredentials(t *testing.T) {
	for _, target := range []string{"https://other.example/", "http://api.leaseweb.com/", "https://api.leaseweb.com/other"} {
		t.Run(target, func(t *testing.T) {
			calls := 0
			supplied := &http.Client{Transport: transportFunc(func(req *http.Request) (*http.Response, error) {
				calls++
				if calls > 1 {
					t.Error("followed redirect with credentials")
				}
				res := response(http.StatusTemporaryRedirect, "secret response")
				res.Header.Set("Location", target)
				return res, nil
			})}
			p := &Provider{APIKey: "test-secret", HTTPClient: supplied}
			_, err := p.GetRecords(context.Background(), "example.com.")
			if err == nil || !strings.Contains(err.Error(), "307") {
				t.Fatalf("error = %v", err)
			}
			if calls != 1 {
				t.Fatalf("requests = %d", calls)
			}
			if supplied.Timeout != 0 || supplied.CheckRedirect != nil {
				t.Fatal("mutated supplied client")
			}
		})
	}
}

func TestTimeoutPolicy(t *testing.T) {
	if got := (&Provider{}).httpClient().Timeout; got != 30*time.Second {
		t.Fatalf("default timeout = %s", got)
	}
	if got := (&Provider{HTTPClient: &http.Client{Timeout: time.Hour}}).httpClient().Timeout; got != 30*time.Second {
		t.Fatalf("timeout cap = %s", got)
	}
	p := &Provider{HTTPClient: &http.Client{Timeout: 10 * time.Millisecond, Transport: transportFunc(func(req *http.Request) (*http.Response, error) {
		<-req.Context().Done()
		return nil, req.Context().Err()
	})}}
	_, err := p.GetRecords(context.Background(), "example.com.")
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("error = %v", err)
	}
}

func TestResponseSanitization(t *testing.T) {
	for _, tc := range []struct {
		name       string
		status     int
		body, want string
	}{
		{"API error", 401, "test-secret\nforged-log-entry", "HTTP 401"},
		{"JSON type error", 200, `{"resourceRecordSets":[{"ttl":"test-secret"}]}`, "invalid Leaseweb"},
		{"valid", 200, `{"_links":{"self":{"href":""},"parent":{"href":""},"validateSet":{"href":""}},"resourceRecordSets":[]}`, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			p := &Provider{HTTPClient: &http.Client{Transport: transportFunc(func(*http.Request) (*http.Response, error) { return response(tc.status, tc.body), nil })}}
			_, err := p.GetRecords(context.Background(), "example.com.")
			if tc.want == "" {
				if err != nil {
					t.Fatal(err)
				}
				return
			}
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("error = %v", err)
			}
			if strings.Contains(err.Error(), "test-secret") || strings.Contains(err.Error(), "forged-log-entry") {
				t.Fatal("response content leaked")
			}
		})
	}
}

func TestConcurrentChallengeUpdates(t *testing.T) {
	// Leaseweb replaces a whole record set at once. This mock locks each request,
	// but the provider must keep the read and write together to avoid losing tokens.
	var mu sync.Mutex
	values := []string{"unrelated"}
	p := &Provider{HTTPClient: &http.Client{Transport: transportFunc(func(req *http.Request) (*http.Response, error) {
		mu.Lock()
		defer mu.Unlock()
		switch req.Method {
		case http.MethodGet:
			body := recordListJSON(t, leasewebRecordSets{ResourceRecordSets: []leasewebRecordSet{{Name: "_acme-challenge.example.com.", Type: "TXT", TTL: 60, Content: values}}})
			return response(200, string(body)), nil
		case http.MethodPut:
			var update leasewebRecordSet
			if err := json.NewDecoder(req.Body).Decode(&update); err != nil {
				return nil, err
			}
			values = update.Content
			return response(200, ""), nil
		default:
			return nil, fmt.Errorf("unexpected method: %s", req.Method)
		}
	})}}
	const count = 20
	run := func(remove bool) {
		var wg sync.WaitGroup
		start := make(chan struct{})
		for i := range count {
			wg.Go(func() {
				<-start
				records := []libdns.Record{libdns.TXT{Name: "_acme-challenge", Text: fmt.Sprintf("token-%d", i)}}
				operation := p.AppendRecords
				if remove {
					operation = p.DeleteRecords
				}
				if _, err := operation(context.Background(), "example.com.", records); err != nil {
					t.Error(err)
				}
			})
		}
		close(start)
		wg.Wait()
	}
	run(false)
	if len(values) != count+1 {
		t.Fatalf("lost challenge tokens: %v", values)
	}
	for i := range count {
		if !slices.Contains(values, fmt.Sprintf("token-%d", i)) {
			t.Fatalf("missing token %d", i)
		}
	}
	run(true)
	if len(values) != 1 || values[0] != "unrelated" {
		t.Fatalf("cleanup changed neighboring record: %v", values)
	}
}

func TestWriteResponseSanitization(t *testing.T) {
	for _, method := range []string{http.MethodPost, http.MethodPut, http.MethodDelete} {
		t.Run(method, func(t *testing.T) {
			p := &Provider{HTTPClient: &http.Client{Transport: transportFunc(func(req *http.Request) (*http.Response, error) {
				if req.Method != method {
					t.Fatalf("method = %s, want %s", req.Method, method)
				}
				return response(400, `{"errorMessage":"test-secret"}`), nil
			})}}
			operation := p.createRecordSet
			if method == http.MethodPut {
				operation = p.updateRecordSet
			}
			if method == http.MethodDelete {
				operation = p.deleteRecordSet
			}
			err := operation(t.Context(), "example.com.", leasewebRecordSet{Name: "example.com.", Type: "TXT", TTL: 60, Content: []string{"value"}})
			if err == nil || !strings.Contains(err.Error(), "HTTP 400") || strings.Contains(err.Error(), "test-secret") {
				t.Fatalf("error = %v", err)
			}
		})
	}
}
