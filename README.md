Leaseweb provider for [`libdns`](https://github.com/libdns/libdns)
=======================

[![Go Reference](https://pkg.go.dev/badge/github.com/libdns/leaseweb.svg)](https://pkg.go.dev/github.com/libdns/leaseweb)

This package implements the [libdns interfaces](https://github.com/libdns/libdns) for [Leaseweb](https://leaseweb.com/), allowing you to manage DNS records using the official [Leaseweb Go SDK](https://github.com/leaseweb/leaseweb-go-sdk/tree/main/dns).

Requires Go 1.26 or newer and libdns v1.1.1.

## Usage

Generate an API key via the [Leaseweb customer portal](https://secure.leaseweb.com/), under Administration -> API Key.

Place the API key in the configuration as `APIKey`. The example below reads it from the `LEASEWEB_API_KEY` environment variable.

For Caddy, use the [Leaseweb DNS adapter](https://github.com/caddy-dns/leaseweb).

## Gotchas

- Leaseweb expects the full domain (`sub.example.com`), while libdns uses `sub` as the name and `example.com` as the zone. The provider handles this conversion. Use `@` for the domain itself.
- When creating or setting records, a TTL of 0 or an unsupported value defaults to 60 seconds. Appending to an existing record set keeps its TTL. When deleting records, a TTL of 0 matches any TTL instead.
- Leaseweb does not expect a trailing dot in the zone; libdns provides one, so we remove it. Zones without a trailing dot work too.

`GetRecords` returns typed libdns records; use `record.RR()` to access the common fields.
`AppendRecords` keeps existing values, `SetRecords` replaces each supplied name/type set, and `DeleteRecords` removes matching records. For deletion, a zero TTL or an empty type or value matches any value for that field; the record name must still match. Changes across multiple sets are not atomic: earlier changes may remain if a later request fails.

## Compiling

### Docker

Run:

```
docker run --rm -it -v "$PWD":/go/src/leaseweb -w /go/src/leaseweb golang:1.26
```

which will drop you in an interactive bash prompt where `go` and friends are available.

For example, you can build the code with `go build`. Run `go test ./...` and `go vet ./...` to check it.

The tests use mocked API responses and do not change live DNS records. GitHub Actions runs the tests with race detection and `go vet` on every push and pull request, using Go 1.26 and the latest stable Go release. No API key is needed.

## Example

```go
package main

import (
	"context"
	"fmt"
	"os"

	"github.com/libdns/leaseweb"
)

func main() {
	apiKey := os.Getenv("LEASEWEB_API_KEY")
	if apiKey == "" {
		fmt.Println("LEASEWEB_API_KEY is not set")
		return
	}
	provider := leaseweb.Provider{APIKey: apiKey}

	records, err := provider.GetRecords(context.TODO(), "example.com")
	if err != nil {
		fmt.Println(err.Error())
		return
	}

	for _, record := range records {
		rr := record.RR()
		fmt.Printf("%s %v %s %s\n", rr.Name, rr.TTL.Seconds(), rr.Type, rr.Data)
	}
}
```

## HTTP requests

Requests time out after 30 seconds and don't follow redirects.
API errors include the HTTP status, but leave
out the response body so it doesn't end up in your logs.

You can set `HTTPClient` before using the provider if you need a custom transport
or a shorter timeout. Redirects are still blocked, and the timeout can't exceed
30 seconds. A custom transport needs to respect the request's context.

## Contributing / developing

Easiest way to get your hands dirty is to use [Caddy](https://github.com/caddyserver/caddy).

Check contributing instructions at [caddy-dns/leaseweb](https://github.com/caddy-dns/leaseweb).
