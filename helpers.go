package leaseweb

import (
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/libdns/libdns"
)

// Leaseweb accepts only these TTL values.
// See https://developer.leaseweb.com/api-docs/domains_v2.html#tag/DNS/operation/domains-resourcerecordsets-post
var supportedTTLs = []int{60, 300, 1800, 3600, 14400, 28800, 43200, 86400}

func fromLibdns(zone string, records []libdns.Record) ([]leasewebRecordSet, error) {
	var sets []leasewebRecordSet
	indices := make(map[string]int)
	for _, record := range records {
		rr := record.RR()
		// libdns v1 supplies names relative to the zone; Leaseweb needs the full name
		// with a trailing dot. For zone example.com.:
		//   _acme-challenge -> _acme-challenge.example.com.
		//   @               -> example.com.
		// Use the zone passed by the caller, including for delegated DNS challenges.
		name := strings.TrimSuffix(libdns.AbsoluteName(rr.Name, zone), ".") + "."
		ttl := int(rr.TTL / time.Second)
		if !slices.Contains(supportedTTLs, ttl) {
			// Use the lowest supported TTL when none was supplied or the value is
			// unsupported. A short TTL suits temporary ACME DNS-01 challenges,
			// which are the main use case for caddy-dns/leaseweb.
			ttl = supportedTTLs[0]
		}
		key := name + "/" + rr.Type
		if i, ok := indices[key]; ok {
			if sets[i].TTL != ttl {
				return nil, fmt.Errorf("different TTL values for %s: %d and %d", name, sets[i].TTL, ttl)
			}
			sets[i].Content = append(sets[i].Content, rr.Data)
		} else {
			indices[key] = len(sets)
			sets = append(sets, leasewebRecordSet{Name: name, Type: rr.Type, TTL: ttl, Content: []string{rr.Data}})
		}
	}
	return sets, nil
}

func fromLeaseweb(zone string, recordSets leasewebRecordSets) ([]libdns.Record, error) {
	var records []libdns.Record
	for _, set := range recordSets.ResourceRecordSets {
		name := libdns.RelativeName(set.Name, zone)
		if name == "" {
			name = "@"
		}
		for _, content := range set.Content {
			rr := libdns.RR{Name: name, Data: content, Type: set.Type, TTL: time.Duration(set.TTL) * time.Second}
			record, err := rr.Parse()
			if err != nil {
				return nil, fmt.Errorf("parsing %s %s: %w", set.Name, set.Type, err)
			}
			records = append(records, record)
		}
	}
	return records, nil
}

func sameSet(a, b leasewebRecordSet) bool {
	return strings.EqualFold(strings.TrimSuffix(a.Name, "."), strings.TrimSuffix(b.Name, ".")) && a.Type == b.Type
}
