// Package leaseweb implements the libdns interfaces for Leaseweb.
//
// Leaseweb API documentation:
// https://developer.leaseweb.com/api-docs/domains_v2.html
package leaseweb

import (
	"context"
	"net/http"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/libdns/libdns"
)

// Provider manages DNS records with Leaseweb.
type Provider struct {
	// APIKey is generated in the Leaseweb customer portal under Administration -> API Key.
	APIKey string `json:"api_token,omitempty"`
	// HTTPClient lets you use a custom transport or a shorter timeout.
	// Set it before using the provider. Requests do not follow redirects and time out after at most 30 seconds.
	HTTPClient *http.Client `json:"-"`
	mutex      sync.Mutex
}

// GetRecords lists all records in the zone.
func (p *Provider) GetRecords(ctx context.Context, zone string) ([]libdns.Record, error) {
	p.mutex.Lock()
	defer p.mutex.Unlock()
	sets, err := p.listRecordSets(ctx, zone)
	if err != nil {
		return nil, err
	}
	return fromLeaseweb(zone, sets)
}

// AppendRecords adds records without replacing existing values.
// It returns the records that were added.
func (p *Provider) AppendRecords(ctx context.Context, zone string, records []libdns.Record) ([]libdns.Record, error) {
	return p.writeRecords(ctx, zone, records, true)
}

// SetRecords replaces the values for each supplied name/type pair.
// It returns the records that were set. Changes are not atomic.
func (p *Provider) SetRecords(ctx context.Context, zone string, records []libdns.Record) ([]libdns.Record, error) {
	return p.writeRecords(ctx, zone, records, false)
}

func (p *Provider) writeRecords(ctx context.Context, zone string, records []libdns.Record, appendOnly bool) ([]libdns.Record, error) {
	p.mutex.Lock()
	defer p.mutex.Unlock()
	sets, err := fromLibdns(zone, records)
	if err != nil {
		return nil, err
	}
	if len(sets) == 0 {
		return nil, nil
	}
	// Check the records before making any changes.
	if _, err := fromLeaseweb(zone, leasewebRecordSets{ResourceRecordSets: sets}); err != nil {
		return nil, err
	}
	existing, err := p.listRecordSets(ctx, zone)
	if err != nil {
		return nil, err
	}
	var result []libdns.Record
	for _, set := range sets {
		found := false
		output := set
		for _, old := range existing.ResourceRecordSets {
			if !sameSet(old, set) {
				continue
			}
			found = true
			if appendOnly {
				// All values in a set share a TTL, so keep the existing one.
				set.TTL = old.TTL
				output.TTL = old.TTL
				requestedContent := set.Content
				output.Content = nil
				set.Content = slices.Clone(old.Content)
				for _, value := range requestedContent {
					if !slices.Contains(set.Content, value) {
						set.Content = append(set.Content, value)
						output.Content = append(output.Content, value)
					}
				}
			}
			break
		}
		if appendOnly && len(output.Content) == 0 {
			continue
		}
		if found {
			err = p.updateRecordSet(ctx, zone, set)
		} else {
			err = p.createRecordSet(ctx, zone, set)
		}
		if err != nil {
			return result, err
		}
		parsed, err := fromLeaseweb(zone, leasewebRecordSets{ResourceRecordSets: []leasewebRecordSet{output}})
		if err != nil {
			return result, err
		}
		result = append(result, parsed...)
	}
	return result, nil
}

// DeleteRecords removes matching records and leaves the others alone.
// A zero TTL or an empty type or value matches any value for that field.
// It returns the records that were deleted; records that are already absent are skipped.
func (p *Provider) DeleteRecords(ctx context.Context, zone string, records []libdns.Record) ([]libdns.Record, error) {
	p.mutex.Lock()
	defer p.mutex.Unlock()
	if len(records) == 0 {
		return nil, nil
	}
	// Deletion preserves zero fields as wildcards; write-time TTL defaults and
	// shared-TTL validation do not apply to these matching constraints.
	requested := make([]libdns.RR, 0, len(records))
	for _, record := range records {
		rr := record.RR()
		rr.Name = strings.TrimSuffix(libdns.AbsoluteName(rr.Name, zone), ".")
		requested = append(requested, rr)
	}
	existing, err := p.listRecordSets(ctx, zone)
	if err != nil {
		return nil, err
	}
	var result []libdns.Record
	for _, old := range existing.ResourceRecordSets {
		remaining, removed := old, old
		remaining.Content, removed.Content = nil, nil
		for _, value := range old.Content {
			matches := slices.ContainsFunc(requested, func(rr libdns.RR) bool {
				if !strings.EqualFold(rr.Name, strings.TrimSuffix(old.Name, ".")) {
					return false
				}
				// Empty fields are wildcards; only check fields the caller supplied.
				if rr.Type != "" && rr.Type != old.Type {
					return false
				}
				if rr.TTL != 0 && rr.TTL != time.Duration(old.TTL)*time.Second {
					return false
				}
				if rr.Data != "" && rr.Data != value {
					return false
				}
				return true
			})
			if matches {
				removed.Content = append(removed.Content, value)
			} else {
				remaining.Content = append(remaining.Content, value)
			}
		}
		if len(removed.Content) == 0 {
			continue
		}
		parsed, parseErr := fromLeaseweb(zone, leasewebRecordSets{ResourceRecordSets: []leasewebRecordSet{removed}})
		if parseErr != nil {
			return result, parseErr
		}
		if len(remaining.Content) == 0 {
			err = p.deleteRecordSet(ctx, zone, old)
		} else {
			err = p.updateRecordSet(ctx, zone, remaining)
		}
		if err != nil {
			return result, err
		}
		result = append(result, parsed...)
	}
	return result, nil
}

// Interface guards.
var (
	_ libdns.RecordGetter   = (*Provider)(nil)
	_ libdns.RecordAppender = (*Provider)(nil)
	_ libdns.RecordSetter   = (*Provider)(nil)
	_ libdns.RecordDeleter  = (*Provider)(nil)
)
