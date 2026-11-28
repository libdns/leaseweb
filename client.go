package leaseweb

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"
)

const (
	apiBaseURL       = "https://api.leaseweb.com"
	requestTimeout   = 30 * time.Second
	maxResponseBytes = 10 << 20 // 10 MiB, including trailing data.
)

func (p *Provider) httpClient() *http.Client {
	// Use a copy so we don't change the caller's client.
	client := http.Client{}
	if p.HTTPClient != nil {
		client = *p.HTTPClient
	}
	if client.Timeout <= 0 || client.Timeout > requestTimeout {
		client.Timeout = requestTimeout
	}
	// Go may forward custom headers on redirects, including X-LSW-Auth.
	// Reject redirects so the API key stays on the original request.
	client.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	return &client
}

func (p *Provider) request(ctx context.Context, method, zone string, set *leasewebRecordSet, body interface{}) (*http.Response, error) {
	endpoint := apiBaseURL + "/hosting/v2/domains/" + url.PathEscape(strings.TrimSuffix(zone, ".")) + "/resourceRecordSets"
	if set != nil {
		endpoint += "/" + url.PathEscape(set.Name) + "/" + url.PathEscape(set.Type)
	}
	var buffer bytes.Buffer
	if body != nil {
		if err := json.NewEncoder(&buffer).Encode(body); err != nil {
			return nil, err
		}
	}
	req, err := http.NewRequestWithContext(ctx, method, endpoint, &buffer)
	if err != nil {
		return nil, err
	}
	req.Header.Set(LeasewebApiKeyHeader, p.APIKey)
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	res, err := p.httpClient().Do(req)
	if err != nil {
		return nil, err
	}
	if res.StatusCode < 200 || res.StatusCode >= 300 {
		defer res.Body.Close()
		// Keep the operation and status for debugging, but omit the response body:
		// the API may echo credentials or DNS values that should not reach logs.
		return nil, fmt.Errorf("Leaseweb API returned HTTP %d (%s) for %s", res.StatusCode, http.StatusText(res.StatusCode), method)
	}
	return res, nil
}

func (p *Provider) listRecordSets(ctx context.Context, zone string) (leasewebRecordSets, error) {
	res, err := p.request(ctx, http.MethodGet, zone, nil, nil)
	if err != nil {
		return leasewebRecordSets{}, err
	}
	defer res.Body.Close()
	data, err := io.ReadAll(io.LimitReader(res.Body, maxResponseBytes+1))
	if err != nil {
		return leasewebRecordSets{}, fmt.Errorf("reading Leaseweb response: %w", err)
	}
	if len(data) > maxResponseBytes {
		return leasewebRecordSets{}, fmt.Errorf("Leaseweb response exceeds %d bytes", maxResponseBytes)
	}
	var sets leasewebRecordSets
	if err := json.Unmarshal(data, &sets); err != nil {
		// JSON errors can include response values. Keep those out of logs.
		return leasewebRecordSets{}, fmt.Errorf("invalid Leaseweb record-list response")
	}
	return sets, nil
}

func (p *Provider) createRecordSet(ctx context.Context, zone string, set leasewebRecordSet) error {
	res, err := p.request(ctx, http.MethodPost, zone, nil, set)
	if err != nil {
		return err
	}
	return res.Body.Close()
}

// Leaseweb replaces the entire set, so callers must include any values they want to keep.
// https://developer.leaseweb.com/api-docs/domains_v2.html#operation/put/domains/{domainName}/resourceRecordSets/{name}/{type}
func (p *Provider) updateRecordSet(ctx context.Context, zone string, set leasewebRecordSet) error {
	res, err := p.request(ctx, http.MethodPut, zone, &set, updateRecordSetRequest{Content: set.Content, TTL: set.TTL})
	if err != nil {
		return err
	}
	return res.Body.Close()
}

// DELETE removes the entire record set. DeleteRecords uses PUT instead when other values remain.
// https://developer.leaseweb.com/api-docs/domains_v2.html#operation/delete/domains/{domainName}/resourceRecordSets/{name}/{type}
func (p *Provider) deleteRecordSet(ctx context.Context, zone string, set leasewebRecordSet) error {
	res, err := p.request(ctx, http.MethodDelete, zone, &set, nil)
	if err != nil {
		return err
	}
	return res.Body.Close()
}
