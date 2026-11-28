package leaseweb

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/netip"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/libdns/libdns"
)

type transportFunc func(*http.Request) (*http.Response, error)

func (f transportFunc) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func TestRecordRoundTrip(t *testing.T) {
	records := []libdns.Record{
		libdns.Address{Name: "@", TTL: time.Minute, IP: netip.MustParseAddr("192.0.2.1")},
		libdns.Address{Name: "www", TTL: time.Minute, IP: netip.MustParseAddr("2001:db8::1")},
		libdns.TXT{Name: "_acme-challenge", TTL: time.Minute, Text: "challenge"},
		libdns.MX{Name: "@", TTL: time.Minute, Preference: 10, Target: "mail.example.com."},
		libdns.SRV{Name: "@", TTL: time.Minute, Service: "sip", Transport: "tcp", Priority: 10, Weight: 5, Port: 5060, Target: "sip.example.com."},
		libdns.RR{Name: "@", TTL: time.Minute, Type: "CUSTOM", Data: "opaque"},
	}
	for _, zone := range []string{"example.com", "example.com."} {
		sets, err := fromLibdns(zone, records)
		if err != nil {
			t.Fatal(err)
		}
		if sets[0].Name != "example.com." || sets[2].Name != "_acme-challenge.example.com." {
			t.Fatalf("unexpected names: %+v", sets)
		}
		got, err := fromLeaseweb(zone, leasewebRecordSets{ResourceRecordSets: sets})
		if err != nil {
			t.Fatal(err)
		}
		if !reflect.DeepEqual(got, records) {
			t.Fatalf("round trip: got %#v, want %#v", got, records)
		}
	}
}

func TestConversionValidation(t *testing.T) {
	_, err := fromLibdns("example.com.", []libdns.Record{libdns.TXT{Name: "@", TTL: time.Minute}, libdns.TXT{Name: "@", TTL: 5 * time.Minute}})
	if err == nil {
		t.Fatal("expected conflicting TTL error")
	}
	_, err = fromLeaseweb("example.com.", leasewebRecordSets{ResourceRecordSets: []leasewebRecordSet{{Name: "example.com.", Type: "A", Content: []string{"invalid"}}}})
	if err == nil {
		t.Fatal("expected invalid address error")
	}
}

func TestRecordOperations(t *testing.T) {
	for _, tc := range []struct {
		name                            string
		existing, input, want, returned []string
		method                          string
	}{
		{"append existing", []string{"old"}, []string{"new"}, []string{"old", "new"}, []string{"new"}, "PUT"},
		{"append duplicate", []string{"old"}, []string{"old"}, nil, nil, ""},
		{"append new", nil, []string{"new"}, []string{"new"}, []string{"new"}, "POST"},
		{"set existing", []string{"old"}, []string{"new", "second"}, []string{"new", "second"}, []string{"new", "second"}, "PUT"},
		{"set new", nil, []string{"new"}, []string{"new"}, []string{"new"}, "POST"},
		{"delete one", []string{"old", "new"}, []string{"new"}, []string{"old"}, []string{"new"}, "PUT"},
		{"delete last", []string{"old"}, []string{"old"}, nil, []string{"old"}, "DELETE"},
		{"delete absent", []string{"old"}, []string{"missing"}, nil, nil, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			writes := 0
			client := &http.Client{Transport: transportFunc(func(r *http.Request) (*http.Response, error) {
				if r.Header.Get("X-LSW-Auth") != "test" {
					t.Error("missing API key")
				}
				base := "/hosting/v2/domains/example.com/resourceRecordSets"
				response := ""
				if r.Method == "GET" {
					if r.URL.Path != base {
						t.Errorf("path = %s", r.URL.Path)
					}
					sets := leasewebRecordSets{}
					if tc.existing != nil {
						sets.ResourceRecordSets = []leasewebRecordSet{{Name: "_acme-challenge.example.com.", Type: "TXT", TTL: 300, Content: tc.existing}}
					}
					data := recordListJSON(t, sets)
					response = string(data)
				} else {
					writes++
					if r.Method != tc.method {
						t.Errorf("method = %s, want %s", r.Method, tc.method)
					}
					path := base
					if r.Method != "POST" {
						path += "/_acme-challenge.example.com./TXT"
					}
					if r.URL.Path != path {
						t.Errorf("path = %s", r.URL.Path)
					}
					if r.Method != "DELETE" {
						var set leasewebRecordSet
						if err := json.NewDecoder(r.Body).Decode(&set); err != nil {
							t.Fatal(err)
						}
						if !reflect.DeepEqual(set.Content, tc.want) {
							t.Errorf("content = %v, want %v", set.Content, tc.want)
						}
						ttl := 60
						if strings.HasPrefix(tc.name, "delete") || tc.name == "append existing" {
							ttl = 300
						}
						if set.TTL != ttl {
							t.Errorf("TTL = %d, want %d", set.TTL, ttl)
						}
						set.Name = "_acme-challenge.example.com."
						set.Type = "TXT"
						response = string(recordSetJSON(t, set))
					}
				}
				return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(response)), Header: http.Header{"Content-Type": {"application/json"}}}, nil
			})}
			p := &Provider{APIKey: "test", HTTPClient: client}
			var input []libdns.Record
			for _, value := range tc.input {
				input = append(input, libdns.TXT{Name: "_acme-challenge", Text: value})
			}
			operation := p.SetRecords
			if strings.HasPrefix(tc.name, "append") {
				operation = p.AppendRecords
			}
			if strings.HasPrefix(tc.name, "delete") {
				operation = p.DeleteRecords
			}
			got, err := operation(context.Background(), "example.com.", input)
			if err != nil {
				t.Fatal(err)
			}
			var values []string
			for _, r := range got {
				txt, ok := r.(libdns.TXT)
				if !ok {
					t.Fatalf("unexpected type %T", r)
				}
				values = append(values, txt.Text)
			}
			if !reflect.DeepEqual(values, tc.returned) {
				t.Errorf("returned = %v, want %v", values, tc.returned)
			}
			expectedWrites := 1
			if tc.method == "" {
				expectedWrites = 0
			}
			if writes != expectedWrites {
				t.Errorf("writes = %d, want %d", writes, expectedWrites)
			}
		})
	}
}

func TestRequestErrors(t *testing.T) {
	for _, tc := range []struct {
		name   string
		status int
		body   string
		err    error
	}{
		{name: "transport", err: errors.New("network failure")},
		{name: "API", status: 401, body: `{"errorMessage":"unauthorized"}`},
		{name: "JSON", status: 200, body: `{`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			client := &http.Client{Transport: transportFunc(func(r *http.Request) (*http.Response, error) {
				if tc.err != nil {
					return nil, tc.err
				}
				return &http.Response{StatusCode: tc.status, Body: io.NopCloser(strings.NewReader(tc.body))}, nil
			})}
			if _, err := (&Provider{HTTPClient: client}).GetRecords(context.Background(), "example.com."); err == nil {
				t.Fatal("expected error")
			}
		})
	}
}

func TestContextCancellation(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	client := &http.Client{Transport: transportFunc(func(r *http.Request) (*http.Response, error) { return nil, r.Context().Err() })}
	if _, err := (&Provider{HTTPClient: client}).GetRecords(ctx, "example.com."); !errors.Is(err, context.Canceled) {
		t.Fatalf("error = %v", err)
	}
}

func TestLeasewebTTLs(t *testing.T) {
	for _, seconds := range []int64{60, 300, 1800, 3600, 14400, 28800, 43200, 86400, 0, 120, -1, 1<<32 + 300} {
		records := []libdns.Record{libdns.TXT{Name: "@", Text: "test", TTL: time.Duration(seconds) * time.Second}}
		sets, err := fromLibdns("example.com.", records)
		if err != nil {
			t.Fatal(err)
		}
		want := seconds
		if seconds == 0 || seconds == 120 || seconds == -1 || seconds == 1<<32+300 {
			want = 60
		}
		if int64(sets[0].TTL) != want {
			t.Errorf("input TTL %d: got %d, want %d", seconds, sets[0].TTL, want)
		}
	}
}

// Include the metadata required by Leaseweb's OpenAPI response schema.
func recordListJSON(t *testing.T, sets leasewebRecordSets) []byte {
	t.Helper()
	records := make([]map[string]any, 0, len(sets.ResourceRecordSets))
	for _, set := range sets.ResourceRecordSets {
		records = append(records, map[string]any{
			"name": set.Name, "type": set.Type, "content": set.Content, "ttl": set.TTL,
			"editable": true, "_links": map[string]any{"self": map[string]string{"href": ""}, "collection": map[string]string{"href": ""}},
		})
	}
	data, err := json.Marshal(map[string]any{
		"resourceRecordSets": records,
		"_links":             map[string]any{"self": map[string]string{"href": ""}, "parent": map[string]string{"href": ""}, "validateSet": map[string]string{"href": ""}},
	})
	if err != nil {
		t.Fatal(err)
	}
	return data
}

func TestMixedCaseAppend(t *testing.T) {
	values := []string{"existing"}
	p := &Provider{HTTPClient: &http.Client{Transport: transportFunc(func(req *http.Request) (*http.Response, error) {
		if req.Method == http.MethodGet {
			return response(200, string(recordListJSON(t, leasewebRecordSets{ResourceRecordSets: []leasewebRecordSet{{Name: "_acme-challenge.example.com.", Type: "TXT", TTL: 60, Content: values}}}))), nil
		}
		var set leasewebRecordSet
		if err := json.NewDecoder(req.Body).Decode(&set); err != nil {
			t.Fatal(err)
		}
		values = set.Content
		return response(200, ""), nil
	})}}
	added, err := p.AppendRecords(t.Context(), "example.com.", []libdns.Record{
		libdns.TXT{Name: "_acme-challenge", Text: "first"},
		libdns.TXT{Name: "_ACME-CHALLENGE", Text: "second"},
	})
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Contains(values, "first") || !slices.Contains(values, "second") {
		t.Fatalf("returned %d added records, stored values = %v", len(added), values)
	}
}

func recordSetJSON(t *testing.T, set leasewebRecordSet) []byte {
	t.Helper()
	var list struct {
		ResourceRecordSets []json.RawMessage `json:"resourceRecordSets"`
	}
	if err := json.Unmarshal(recordListJSON(t, leasewebRecordSets{ResourceRecordSets: []leasewebRecordSet{set}}), &list); err != nil {
		t.Fatal(err)
	}
	return list.ResourceRecordSets[0]
}

func TestDeleteMatching(t *testing.T) {
	for _, tc := range []struct {
		name  string
		input []libdns.Record
		want  []string
	}{
		{"TTL mismatch", []libdns.Record{libdns.TXT{Name: "@", Text: "first", TTL: 5 * time.Minute}}, nil},
		{"TTL exact", []libdns.Record{libdns.TXT{Name: "@", Text: "first", TTL: time.Minute}}, []string{"first"}},
		{"TTL wildcard", []libdns.Record{libdns.TXT{Name: "@", Text: "first"}}, []string{"first"}},
		{"value wildcard", []libdns.Record{libdns.TXT{Name: "@"}}, []string{"first", "second"}},
		{"type wildcard", []libdns.Record{libdns.RR{Name: "@", Data: "first"}}, []string{"first"}},
		{"all wildcards", []libdns.Record{libdns.RR{Name: "@"}}, []string{"first", "second"}},
		{"different constraints", []libdns.Record{libdns.TXT{Name: "@", Text: "first", TTL: time.Minute}, libdns.TXT{Name: "@", Text: "second", TTL: 5 * time.Minute}}, []string{"first"}},
		{"case and overlapping requests", []libdns.Record{libdns.TXT{Name: "EXAMPLE.com.", Text: "first"}, libdns.TXT{Name: "@", Text: "first"}}, []string{"first"}},
		{"different name", []libdns.Record{libdns.RR{Name: "other"}}, nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			old := leasewebRecordSet{Name: "example.com.", Type: "TXT", TTL: 60, Content: []string{"first", "second"}}
			writes := 0
			p := &Provider{HTTPClient: &http.Client{Transport: transportFunc(func(req *http.Request) (*http.Response, error) {
				if req.Method == http.MethodGet {
					return response(200, string(recordListJSON(t, leasewebRecordSets{ResourceRecordSets: []leasewebRecordSet{old}}))), nil
				}
				writes++
				if len(tc.want) == 2 {
					if req.Method != http.MethodDelete {
						t.Fatalf("method = %s", req.Method)
					}
					return response(204, ""), nil
				}
				if req.Method != http.MethodPut {
					t.Fatalf("method = %s", req.Method)
				}
				var update leasewebRecordSet
				if err := json.NewDecoder(req.Body).Decode(&update); err != nil {
					t.Fatal(err)
				}
				if !slices.Equal(update.Content, []string{"second"}) || update.TTL != 60 {
					t.Fatalf("unexpected remaining set: %+v", update)
				}
				old.Content = update.Content
				return response(200, string(recordSetJSON(t, old))), nil
			})}}
			got, err := p.DeleteRecords(t.Context(), "example.com.", tc.input)
			if err != nil {
				t.Fatal(err)
			}
			var values []string
			for _, r := range got {
				values = append(values, r.RR().Data)
			}
			if !slices.Equal(values, tc.want) {
				t.Fatalf("removed = %v, want %v", values, tc.want)
			}
			wantWrites := 0
			if len(tc.want) > 0 {
				wantWrites = 1
			}
			if writes != wantWrites {
				t.Fatalf("writes = %d, want %d", writes, wantWrites)
			}
		})
	}
}

func TestPartialWriteFailures(t *testing.T) {
	for _, operation := range []string{"append", "set", "delete"} {
		t.Run(operation, func(t *testing.T) {
			writes := 0
			p := &Provider{HTTPClient: &http.Client{Transport: transportFunc(func(req *http.Request) (*http.Response, error) {
				if req.Method == http.MethodGet {
					sets := leasewebRecordSets{}
					if operation == "delete" {
						for _, name := range []string{"first", "second"} {
							sets.ResourceRecordSets = append(sets.ResourceRecordSets, leasewebRecordSet{Name: name + ".example.com.", Type: "TXT", TTL: 60, Content: []string{"value"}})
						}
					}
					return response(200, string(recordListJSON(t, sets))), nil
				}
				writes++
				if writes == 2 {
					return response(500, `{"errorMessage":"failure"}`), nil
				}
				if operation == "delete" {
					return response(204, ""), nil
				}
				var set leasewebRecordSet
				if err := json.NewDecoder(req.Body).Decode(&set); err != nil {
					t.Fatal(err)
				}
				return response(201, string(recordSetJSON(t, set))), nil
			})}}
			call := p.AppendRecords
			if operation == "set" {
				call = p.SetRecords
			}
			if operation == "delete" {
				call = p.DeleteRecords
			}
			got, err := call(t.Context(), "example.com.", []libdns.Record{libdns.TXT{Name: "first", Text: "value"}, libdns.TXT{Name: "second", Text: "value"}})
			if err == nil || !strings.Contains(err.Error(), "HTTP 500") {
				t.Fatalf("error = %v", err)
			}
			if len(got) != 1 || got[0].RR().Name != "first" || writes != 2 {
				t.Fatalf("returned = %v, writes = %d", got, writes)
			}
		})
	}
}
