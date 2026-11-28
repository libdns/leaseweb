package leaseweb

import (
	"fmt"
	"strings"
	"time"

	"github.com/libdns/libdns"
)

func fromLibdns(zone string, records []libdns.Record) ([]leasewebRecordSet, error) {
	var sets []leasewebRecordSet
	indices := make(map[string]int)
	for _, record := range records {
		rr := record.RR()
		name := strings.TrimSuffix(libdns.AbsoluteName(rr.Name, zone), ".") + "."
		ttl := int(rr.TTL / time.Second)
		if ttl == 0 {
			ttl = 60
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
