package leaseweb

// Internal record sets used by the libdns conversion and update logic.
type leasewebRecordSet struct {
	Name    string   `json:"name"`
	Type    string   `json:"type"`
	Content []string `json:"content"`
	TTL     int      `json:"ttl"`
}

type leasewebRecordSets struct {
	ResourceRecordSets []leasewebRecordSet `json:"resourceRecordSets"`
}
