package leaseweb

// Leaseweb API models. Only the fields used by this package are included.
type leasewebRecordSet struct {
	Name    string   `json:"name"`
	Type    string   `json:"type"`
	Content []string `json:"content"`
	TTL     int      `json:"ttl"`
}

type leasewebRecordSets struct {
	ResourceRecordSets []leasewebRecordSet `json:"resourceRecordSets"`
}

// Leaseweb API error fields.
type leasewebHttpError struct {
	ErrorMessage  string `json:"errorMessage"`
	UserMessage   string `json:"userMessage"`
	CorrelationId string `json:"correlationId"`
	// The API returns an object here.
	ErrorDetails string `json:"errorDetails"`
}

// Request body for updating a record set.
// https://developer.leaseweb.com/api-docs/domains_v2.html#operation/put/domains/{domainName}/resourceRecordSets/{name}/{type}
type updateRecordSetRequest struct {
	Content []string `json:"content"`
	TTL     int      `json:"ttl"`
}
