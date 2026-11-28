package leaseweb

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"time"

	dns "github.com/leaseweb/leaseweb-go-sdk/dns/v2"
)

const (
	apiBaseURL     = "https://api.leaseweb.com"
	requestTimeout = 30 * time.Second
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

func (p *Provider) api() dns.DnsAPI {
	cfg := dns.NewConfiguration()
	cfg.Servers = dns.ServerConfigurations{{URL: apiBaseURL + "/hosting/v2"}}
	cfg.HTTPClient = p.httpClient()
	cfg.AddDefaultHeader(LeasewebApiKeyHeader, p.APIKey)
	return dns.NewAPIClient(cfg).DnsAPI
}

func apiError(res *http.Response, err error) error {
	if res != nil {
		defer res.Body.Close()
		// The API may echo credentials or DNS values. Never expose its error body.
		if res.StatusCode < 200 || res.StatusCode >= 300 {
			return fmt.Errorf("Leaseweb API returned HTTP %d (%s)", res.StatusCode, http.StatusText(res.StatusCode))
		}
	}
	if _, ok := errors.AsType[*dns.GenericOpenAPIError](err); ok {
		// SDK decoding errors may also contain response values.
		return errors.New("invalid Leaseweb API response")
	}
	return err
}

func (p *Provider) listRecordSets(ctx context.Context, zone string) (leasewebRecordSets, error) {
	api := p.api()
	result, res, err := api.GetResourceRecordSetList(ctx, strings.TrimSuffix(zone, ".")).Execute()
	if err = apiError(res, err); err != nil {
		return leasewebRecordSets{}, err
	}
	if result == nil {
		return leasewebRecordSets{}, errors.New("invalid Leaseweb record-list response")
	}
	sets := leasewebRecordSets{ResourceRecordSets: make([]leasewebRecordSet, 0, len(result.ResourceRecordSets))}
	for _, set := range result.ResourceRecordSets {
		sets.ResourceRecordSets = append(sets.ResourceRecordSets, leasewebRecordSet{
			Name: set.Name, Type: string(set.Type), TTL: int(set.Ttl), Content: set.Content,
		})
	}
	return sets, nil
}

func (p *Provider) createRecordSet(ctx context.Context, zone string, set leasewebRecordSet) error {
	api := p.api()
	_, res, err := api.CreateResourceRecordSet(ctx, strings.TrimSuffix(zone, ".")).ResourceRecordSet(dns.ResourceRecordSet{
		Name: set.Name, Type: dns.ResourceRecordSetType(set.Type), Content: set.Content, Ttl: dns.Ttl(set.TTL),
	}).Execute()
	return apiError(res, err)
}

// Leaseweb replaces the entire set, so callers must include any values they want to keep.
// https://developer.leaseweb.com/api-docs/domains_v2.html#operation/put/domains/{domainName}/resourceRecordSets/{name}/{type}
func (p *Provider) updateRecordSet(ctx context.Context, zone string, set leasewebRecordSet) error {
	api := p.api()
	_, res, err := api.UpdateResourceRecordSet(ctx, strings.TrimSuffix(zone, "."), set.Name, set.Type).
		UpdateResourceRecordSetOpts(dns.UpdateResourceRecordSetOpts{Content: set.Content, Ttl: dns.Ttl(set.TTL)}).Execute()
	return apiError(res, err)
}

// DELETE removes the entire record set. DeleteRecords uses PUT instead when other values remain.
// https://developer.leaseweb.com/api-docs/domains_v2.html#operation/delete/domains/{domainName}/resourceRecordSets/{name}/{type}
func (p *Provider) deleteRecordSet(ctx context.Context, zone string, set leasewebRecordSet) error {
	api := p.api()
	res, err := api.DeleteResourceRecordSet(ctx, strings.TrimSuffix(zone, "."), set.Name, set.Type).Execute()
	return apiError(res, err)
}
